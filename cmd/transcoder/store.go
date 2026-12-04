package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emilianooferreyra/dubvault/internal/db"
)

// errCommitUnknown marks a failed COMMIT: the connection can drop after the
// server committed, so the import may be saved. Any earlier error means the
// transaction was rolled back.
var errCommitUnknown = errors.New("commit outcome unknown")

// txBeginner is satisfied by *pgxpool.Pool.
type txBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// saveNewItem creates the item and its asset and, when collection is set,
// appends the item to it, all in one transaction: an import either shows up
// complete or not at all. It returns the item's position in the collection.
func saveNewItem(ctx context.Context, pool txBeginner, item db.CreatePlayableItemParams,
	asset db.UpsertAssetParams, collection *uuid.UUID,
) (*int32, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	// After Commit this is a no-op.
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := db.New(tx)

	if err := q.CreatePlayableItem(ctx, item); err != nil {
		return nil, fmt.Errorf("create item: %w", err)
	}
	if err := q.UpsertAsset(ctx, asset); err != nil {
		return nil, fmt.Errorf("save asset: %w", err)
	}

	var position *int32
	if collection != nil {
		if _, err := q.LockCollection(ctx, *collection); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, fmt.Errorf("collection %s does not exist", *collection)
			}
			return nil, fmt.Errorf("lock collection: %w", err)
		}
		next, err := q.NextCollectionPosition(ctx, *collection)
		if err != nil {
			return nil, fmt.Errorf("next position: %w", err)
		}
		err = q.AddCollectionItem(ctx, db.AddCollectionItemParams{
			CollectionID: *collection, ItemID: item.ID, Position: next, AddedAt: time.Now(),
		})
		if err != nil {
			return nil, fmt.Errorf("add to collection: %w", err)
		}
		if err := q.RefreshCollectionItemCount(ctx, *collection); err != nil {
			return nil, fmt.Errorf("count collection items: %w", err)
		}
		position = &next
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w: %w", errCommitUnknown, err)
	}
	return position, nil
}

// discardAfterFailedSave removes the HLS folder of an import whose save
// failed, but only when the transaction surely rolled back. After a failed
// commit the item may be saved (or still being saved), so the folder stays:
// an orphan folder is harmless, an item without its audio is not. It reports
// whether the folder was removed.
func discardAfterFailedSave(saveErr error, mediaDir string, itemID uuid.UUID) (bool, error) {
	if errors.Is(saveErr, errCommitUnknown) {
		return false, nil
	}
	if err := os.RemoveAll(filepath.Join(mediaDir, itemID.String())); err != nil {
		return false, fmt.Errorf("remove package: %w", err)
	}
	return true, nil
}

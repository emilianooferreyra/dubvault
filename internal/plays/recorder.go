package plays

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emilianooferreyra/dubvault/internal/db"
)

// Recorder stores a batch of plays. The handler depends on this interface,
// so the direct database write can be replaced by a queue producer (NATS,
// Kafka) without touching HTTP code.
type Recorder interface {
	Record(ctx context.Context, userID uuid.UUID, events []Event) (Result, error)
}

// TxBeginner is satisfied by *pgxpool.Pool.
type TxBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// DBRecorder writes the whole batch in one transaction: either every event of
// the request is stored or none is, and the client retries the same batch.
type DBRecorder struct {
	db TxBeginner
}

func NewDBRecorder(db TxBeginner) *DBRecorder {
	return &DBRecorder{db: db}
}

func (r *DBRecorder) Record(ctx context.Context, userID uuid.UUID, events []Event) (Result, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("begin: %w", err)
	}
	// After Commit, Rollback is a no-op.
	defer func() { _ = tx.Rollback(ctx) }()
	q := db.New(tx)

	exists, err := q.UserExists(ctx, userID)
	if err != nil {
		return Result{}, fmt.Errorf("check user: %w", err)
	}
	if !exists {
		return Result{}, ErrUnknownUser
	}

	known, err := knownItems(ctx, q, events)
	if err != nil {
		return Result{}, err
	}

	var res Result
	for _, e := range events {
		if !known[e.ItemID] {
			res.Rejected++
			continue
		}
		n, err := q.InsertPlay(ctx, db.InsertPlayParams{
			EventID:      e.EventID,
			UserID:       userID,
			ItemID:       e.ItemID,
			CollectionID: e.CollectionID,
			PlayedAt:     e.PlayedAt,
		})
		if err != nil {
			return Result{}, fmt.Errorf("insert play %s: %w", e.EventID, err)
		}
		if n == 0 {
			res.Duplicates++
			continue
		}
		res.Accepted++

		// Only the collection the user played from moves up in their library,
		// not every collection that contains the item.
		if e.CollectionID != nil {
			if err := q.TouchLastListened(ctx, db.TouchLastListenedParams{
				PlayedAt:     e.PlayedAt,
				UserID:       userID,
				CollectionID: *e.CollectionID,
			}); err != nil {
				return Result{}, fmt.Errorf("touch last listened: %w", err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return Result{}, fmt.Errorf("commit: %w", err)
	}
	return res, nil
}

// knownItems looks up every item of the batch in one query. An item deleted
// after the client played it is rejected instead of failing the batch, so an
// offline client is never stuck retrying a batch that can't succeed.
func knownItems(ctx context.Context, q *db.Queries, events []Event) (map[uuid.UUID]bool, error) {
	ids := make([]uuid.UUID, 0, len(events))
	for _, e := range events {
		ids = append(ids, e.ItemID)
	}
	found, err := q.ExistingItemIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("look up items: %w", err)
	}
	known := make(map[uuid.UUID]bool, len(found))
	for _, id := range found {
		known[id] = true
	}
	return known, nil
}

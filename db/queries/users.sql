-- name: CreateUser :exec
INSERT INTO users (id) VALUES ($1);

-- name: UserExists :one
SELECT EXISTS (SELECT 1 FROM users WHERE id = @id);

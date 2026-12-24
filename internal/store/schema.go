package store

import (
	"context"
	"database/sql"
	"fmt"
)

// migrations are applied in order, and PRAGMA user_version counts how many a
// database has had. Append to this list; never edit an entry that has shipped.
var migrations = []string{`
CREATE TABLE ingredients (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	key      TEXT NOT NULL UNIQUE,            -- kitchen.Key(name)
	name     TEXT NOT NULL,
	category TEXT NOT NULL,
	custom   INTEGER NOT NULL DEFAULT 0       -- typed by the user, not in the catalog
) STRICT;

CREATE TABLE ingredient_aliases (
	key           TEXT PRIMARY KEY,           -- kitchen.Key(name)
	name          TEXT NOT NULL,
	ingredient_id INTEGER NOT NULL REFERENCES ingredients(id) ON DELETE CASCADE
) STRICT;

CREATE TABLE pantry (
	ingredient_id INTEGER PRIMARY KEY REFERENCES ingredients(id)
) STRICT;

CREATE TABLE recipes (
	id          TEXT PRIMARY KEY,
	title       TEXT NOT NULL,
	description TEXT NOT NULL,
	minutes     INTEGER NOT NULL,
	servings    INTEGER NOT NULL,
	steps       TEXT NOT NULL                 -- JSON array of strings
) STRICT;

CREATE TABLE recipe_ingredients (
	recipe_id     TEXT NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
	ingredient_id INTEGER NOT NULL REFERENCES ingredients(id),
	position      INTEGER NOT NULL,
	quantity      REAL NOT NULL,              -- 0 means to taste
	unit          TEXT NOT NULL,
	note          TEXT NOT NULL,
	optional      INTEGER NOT NULL,
	PRIMARY KEY (recipe_id, ingredient_id)
) STRICT;
CREATE INDEX recipe_ingredients_by_ingredient ON recipe_ingredients (ingredient_id);

CREATE TABLE selected_recipes (
	recipe_id TEXT PRIMARY KEY REFERENCES recipes(id) ON DELETE CASCADE
) STRICT;
`, `
-- Accounts. Before this there was one pantry and nobody to ask whose it was, so
-- it waits here for the first account. Everything else came from the catalog,
-- which is loaded again after the migrations.
CREATE TABLE unclaimed_pantry (name TEXT PRIMARY KEY) STRICT;
INSERT INTO unclaimed_pantry SELECT DISTINCT i.name FROM pantry p JOIN ingredients i ON i.id = p.ingredient_id;

DROP TABLE selected_recipes;
DROP TABLE recipe_ingredients;
DROP TABLE recipes;
DROP TABLE pantry;
DROP TABLE ingredient_aliases;
DROP TABLE ingredients;

CREATE TABLE users (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	email         TEXT NOT NULL UNIQUE,       -- auth.NormalizeEmail
	password_hash TEXT NOT NULL,
	created_at    INTEGER NOT NULL            -- Unix seconds, like every time here
) STRICT;

CREATE TABLE sessions (
	token_hash BLOB PRIMARY KEY,              -- SHA-256: a leaked database holds no usable tokens
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at INTEGER NOT NULL
) STRICT;
CREATE INDEX sessions_by_user ON sessions (user_id);

CREATE TABLE ingredients (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id  INTEGER REFERENCES users(id) ON DELETE CASCADE, -- NULL: from the catalog, shared by all
	key      TEXT NOT NULL,                   -- from kitchen.LookupKeys(name)
	name     TEXT NOT NULL,
	category TEXT NOT NULL
) STRICT;
CREATE UNIQUE INDEX ingredients_by_key ON ingredients (ifnull(user_id, 0), key);

CREATE TABLE ingredient_aliases (
	key           TEXT PRIMARY KEY,           -- kitchen.Key(name)
	name          TEXT NOT NULL,
	ingredient_id INTEGER NOT NULL REFERENCES ingredients(id) ON DELETE CASCADE
) STRICT;
CREATE INDEX ingredient_aliases_by_ingredient ON ingredient_aliases (ingredient_id);

CREATE TABLE pantry (
	user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	ingredient_id INTEGER NOT NULL REFERENCES ingredients(id),
	PRIMARY KEY (user_id, ingredient_id)
) STRICT;
CREATE INDEX pantry_by_ingredient ON pantry (ingredient_id);

CREATE TABLE recipes (
	id          TEXT PRIMARY KEY,
	user_id     INTEGER REFERENCES users(id) ON DELETE CASCADE, -- NULL: from the catalog
	title       TEXT NOT NULL,
	description TEXT NOT NULL,
	minutes     INTEGER NOT NULL,             -- 0: not given
	servings    INTEGER NOT NULL,             -- 0: not given
	steps       TEXT NOT NULL                 -- JSON array of strings
) STRICT;
CREATE INDEX recipes_by_user ON recipes (user_id);

CREATE TABLE recipe_ingredients (
	recipe_id     TEXT NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
	position      INTEGER NOT NULL,
	ingredient_id INTEGER NOT NULL REFERENCES ingredients(id),
	text          TEXT NOT NULL,              -- the line as written; the rest is kitchen.ParseLine(text)
	name          TEXT NOT NULL,
	quantity      REAL NOT NULL,
	unit          TEXT NOT NULL,
	optional      INTEGER NOT NULL,
	PRIMARY KEY (recipe_id, position)
) STRICT;
CREATE INDEX recipe_ingredients_by_ingredient ON recipe_ingredients (ingredient_id);

CREATE TABLE selected_recipes (
	user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	recipe_id TEXT NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
	PRIMARY KEY (user_id, recipe_id)
) STRICT;
CREATE INDEX selected_recipes_by_recipe ON selected_recipes (recipe_id);
`}

func (s *Store) migrate(ctx context.Context) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if version > len(migrations) {
			return fmt.Errorf("the database was made by a newer version of the app (schema %d, this app knows %d)", version, len(migrations))
		}
		for ; version < len(migrations); version++ {
			if _, err := tx.ExecContext(ctx, migrations[version]); err != nil {
				return fmt.Errorf("migration %d: %w", version+1, err)
			}
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version))
		return err
	})
}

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

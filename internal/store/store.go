// Package store keeps the pantry, the recipes and the selection in SQLite.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // pure Go, so the app builds without a C compiler

	"github.com/daniellippross/curly-spork/internal/catalog"
	"github.com/daniellippross/curly-spork/internal/kitchen"
)

var (
	// ErrNotFound means the ingredient or recipe does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalidName means the text cannot be an ingredient name.
	ErrInvalidName = errors.New("ingredient names need a letter or digit and at most 60 characters")
)

const maxNameLength = 60

// Store is the app's database.
type Store struct {
	db *sql.DB
}

// Open opens the database file, creating it and updating its schema if needed.
func Open(ctx context.Context, path string) (*Store, error) {
	pragmas := url.Values{
		"_pragma": {"foreign_keys(1)", "busy_timeout(5000)", "journal_mode(WAL)"},
		"_txlock": {"immediate"},
	}
	escaped := (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
	db, err := sql.Open("sqlite", "file:"+escaped+"?"+pragmas.Encode())
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) inTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // does nothing after a commit
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Sync makes the stored ingredients and recipes match the catalog. The pantry
// and the selected recipes are kept.
func (s *Store) Sync(ctx context.Context, c catalog.Catalog) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		exec := func(query string, args ...any) error {
			_, err := tx.ExecContext(ctx, query, args...)
			return err
		}

		// Treat every ingredient as custom until the catalog claims it.
		// Whatever is left over at the end was removed from the catalog.
		if err := errors.Join(
			exec("DELETE FROM recipe_ingredients"),
			exec("DELETE FROM ingredient_aliases"),
			exec("UPDATE ingredients SET custom = 1"),
		); err != nil {
			return err
		}

		ids := map[string]int64{}
		for _, g := range c.Groups {
			for _, in := range g.Ingredients {
				var id int64
				err := tx.QueryRowContext(ctx, `
					INSERT INTO ingredients (key, name, category) VALUES (?, ?, ?)
					ON CONFLICT (key) DO UPDATE SET name = excluded.name, category = excluded.category, custom = 0
					RETURNING id`, kitchen.Key(in.Name), in.Name, g.Category).Scan(&id)
				if err != nil {
					return fmt.Errorf("ingredient %q: %w", in.Name, err)
				}
				ids[in.Name] = id
				for _, alias := range in.Aliases {
					key := kitchen.Key(alias)
					// If the user had typed this name before it became an
					// alias, move their pantry entry to the real ingredient.
					if err := errors.Join(
						exec("INSERT INTO ingredient_aliases (key, name, ingredient_id) VALUES (?, ?, ?)", key, alias, id),
						exec(`INSERT OR IGNORE INTO pantry (ingredient_id)
							SELECT ? FROM pantry JOIN ingredients i ON i.id = ingredient_id WHERE i.key = ?`, id, key),
						exec("DELETE FROM pantry WHERE ingredient_id = (SELECT id FROM ingredients WHERE key = ?)", key),
					); err != nil {
						return fmt.Errorf("alias %q: %w", alias, err)
					}
				}
			}
		}

		recipeIDs := make([]string, 0, len(c.Recipes))
		for _, r := range c.Recipes {
			recipeIDs = append(recipeIDs, r.ID)
			steps, err := json.Marshal(r.Steps)
			if err != nil {
				return err
			}
			if err := exec(`
				INSERT INTO recipes (id, title, description, minutes, servings, steps) VALUES (?, ?, ?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET title = excluded.title, description = excluded.description,
					minutes = excluded.minutes, servings = excluded.servings, steps = excluded.steps`,
				r.ID, r.Title, r.Description, r.Minutes, r.Servings, string(steps)); err != nil {
				return fmt.Errorf("recipe %q: %w", r.ID, err)
			}
			for i, in := range r.Ingredients {
				if err := exec(`
					INSERT INTO recipe_ingredients (recipe_id, ingredient_id, position, quantity, unit, note, optional)
					VALUES (?, ?, ?, ?, ?, ?, ?)`,
					r.ID, ids[in.Name], i, in.Quantity, in.Unit, in.Note, in.Optional); err != nil {
					return fmt.Errorf("recipe %q, ingredient %q: %w", r.ID, in.Name, err)
				}
			}
		}
		keep, err := json.Marshal(recipeIDs)
		if err != nil {
			return err
		}
		return errors.Join(
			exec("DELETE FROM recipes WHERE id NOT IN (SELECT value FROM json_each(?))", string(keep)),
			exec("UPDATE ingredients SET category = ? WHERE custom = 1", kitchen.CategoryOther),
			exec(deleteUnusedCustom),
		)
	})
}

// deleteUnusedCustom forgets names the user typed and no longer has, so that
// typos do not linger in the ingredient list.
const deleteUnusedCustom = `
	DELETE FROM ingredients WHERE custom = 1
		AND id NOT IN (SELECT ingredient_id FROM pantry)
		AND id NOT IN (SELECT ingredient_id FROM recipe_ingredients)`

// Ingredients lists every known ingredient by name.
func (s *Store) Ingredients(ctx context.Context) ([]kitchen.Ingredient, error) {
	return query(ctx, s.db, func(rows *sql.Rows) (kitchen.Ingredient, error) {
		var in kitchen.Ingredient
		var aliases string
		if err := rows.Scan(&in.ID, &in.Name, &in.Category, &aliases); err != nil {
			return in, err
		}
		return in, json.Unmarshal([]byte(aliases), &in.Aliases)
	}, `
		SELECT i.id, i.name, i.category, (
			SELECT json_group_array(a.name ORDER BY a.name) FROM ingredient_aliases a WHERE a.ingredient_id = i.id
		) FROM ingredients i ORDER BY i.name`)
}

const pantryQuery = `
	SELECT i.id, i.name, i.category,
		(SELECT count(*) FROM recipe_ingredients ri WHERE ri.ingredient_id = i.id)
	FROM pantry p JOIN ingredients i ON i.id = p.ingredient_id `

func scanPantryItem(rows *sql.Rows) (kitchen.PantryItem, error) {
	var p kitchen.PantryItem
	return p, rows.Scan(&p.ID, &p.Name, &p.Category, &p.RecipeCount)
}

// Pantry lists what the user has at home, by category and name.
func (s *Store) Pantry(ctx context.Context) ([]kitchen.PantryItem, error) {
	return query(ctx, s.db, scanPantryItem, pantryQuery+"ORDER BY i.category, i.name")
}

// AddToPantry records that the user has an ingredient. The name can be any
// spelling or alias; the result carries the canonical name. Unknown names
// become custom ingredients. Adding something twice is not an error.
func (s *Store) AddToPantry(ctx context.Context, name string) (kitchen.PantryItem, error) {
	name = strings.Join(strings.Fields(name), " ")
	key := kitchen.Key(name)
	if key == "" || len([]rune(name)) > maxNameLength {
		return kitchen.PantryItem{}, ErrInvalidName
	}
	var item kitchen.PantryItem
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `
			SELECT id FROM ingredients WHERE key = ?1
			UNION ALL SELECT ingredient_id FROM ingredient_aliases WHERE key = ?1
			LIMIT 1`, key).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			err = tx.QueryRowContext(ctx,
				"INSERT INTO ingredients (key, name, category, custom) VALUES (?, ?, ?, 1) RETURNING id",
				key, strings.ToLower(name), kitchen.CategoryOther).Scan(&id)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO pantry (ingredient_id) VALUES (?)", id); err != nil {
			return err
		}
		items, err := query(ctx, tx, scanPantryItem, pantryQuery+"WHERE i.id = ?", id)
		if err != nil {
			return err
		}
		item = items[0]
		return nil
	})
	return item, err
}

// RemoveFromPantry records that the user has run out of an ingredient.
// Removing something that is not there is not an error.
func (s *Store) RemoveFromPantry(ctx context.Context, ingredientID int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM pantry WHERE ingredient_id = ?", ingredientID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, deleteUnusedCustom)
		return err
	})
}

// Recipes returns every recipe, checked against the pantry.
func (s *Store) Recipes(ctx context.Context) ([]kitchen.Recipe, error) {
	return s.recipes(ctx, "", "")
}

// SelectedRecipes returns the recipes the user has selected.
func (s *Store) SelectedRecipes(ctx context.Context) ([]kitchen.Recipe, error) {
	return s.recipes(ctx, "WHERE r.id IN (SELECT recipe_id FROM selected_recipes)", "")
}

// Recipe returns one recipe, or ErrNotFound.
func (s *Store) Recipe(ctx context.Context, id string) (kitchen.Recipe, error) {
	found, err := s.recipes(ctx, "WHERE r.id = ?1", id)
	if err != nil {
		return kitchen.Recipe{}, err
	}
	if len(found) == 0 {
		return kitchen.Recipe{}, ErrNotFound
	}
	return found[0], nil
}

// recipes loads recipes in one query, so that the pantry cannot change between
// reading one recipe and the next. The filter may refer to id as ?1.
func (s *Store) recipes(ctx context.Context, filter, id string) ([]kitchen.Recipe, error) {
	return query(ctx, s.db, func(rows *sql.Rows) (kitchen.Recipe, error) {
		var r kitchen.Recipe
		var steps, ingredients string
		if err := rows.Scan(&r.ID, &r.Title, &r.Description, &r.Minutes, &r.Servings, &r.Selected, &steps, &ingredients); err != nil {
			return r, err
		}
		return r, errors.Join(
			json.Unmarshal([]byte(steps), &r.Steps),
			json.Unmarshal([]byte(ingredients), &r.Ingredients),
		)
	}, `
		SELECT r.id, r.title, r.description, r.minutes, r.servings,
			EXISTS (SELECT 1 FROM selected_recipes s WHERE s.recipe_id = r.id),
			r.steps,
			(SELECT json_group_array(json_object(
				'ingredientId', i.id, 'name', i.name, 'category', i.category,
				'quantity', ri.quantity, 'unit', ri.unit, 'note', ri.note,
				'optional', json(iif(ri.optional, 'true', 'false')),
				'inPantry', json(iif(p.ingredient_id IS NULL, 'false', 'true'))
			) ORDER BY ri.position)
			FROM recipe_ingredients ri
			JOIN ingredients i ON i.id = ri.ingredient_id
			LEFT JOIN pantry p ON p.ingredient_id = i.id
			WHERE ri.recipe_id = r.id)
		FROM recipes r `+filter+` ORDER BY r.title`, id)
}

// Select adds a recipe to the selection. It returns ErrNotFound if there is no
// such recipe.
func (s *Store) Select(ctx context.Context, recipeID string) error {
	if _, err := s.Recipe(ctx, recipeID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, "INSERT OR IGNORE INTO selected_recipes (recipe_id) VALUES (?)", recipeID)
	return err
}

// Deselect takes a recipe out of the selection. Deselecting a recipe that is
// not selected is not an error.
func (s *Store) Deselect(ctx context.Context, recipeID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM selected_recipes WHERE recipe_id = ?", recipeID)
	return err
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func query[T any](ctx context.Context, db querier, scan func(*sql.Rows) (T, error), q string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{} // never nil, so that it encodes as [] and not null
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

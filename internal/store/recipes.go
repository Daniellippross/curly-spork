package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/daniellippross/curly-spork/internal/kitchen"
)

// visible limits a query on recipes r to those the user ?1 can see.
const visible = "(r.user_id IS NULL OR r.user_id = ?1)"

// Recipes returns every recipe the user can see, checked against their pantry.
func (a *Account) Recipes(ctx context.Context) ([]kitchen.Recipe, error) {
	return a.recipes(ctx, visible)
}

// SelectedRecipes returns the recipes the user has selected.
func (a *Account) SelectedRecipes(ctx context.Context) ([]kitchen.Recipe, error) {
	return a.recipes(ctx, visible+" AND s.recipe_id IS NOT NULL")
}

// Recipe returns one recipe, or ErrNotFound.
func (a *Account) Recipe(ctx context.Context, id string) (kitchen.Recipe, error) {
	found, err := a.recipes(ctx, visible+" AND r.id = ?2", id)
	if err != nil {
		return kitchen.Recipe{}, err
	}
	if len(found) == 0 {
		return kitchen.Recipe{}, ErrNotFound
	}
	return found[0], nil
}

// recipes loads recipes in one query, so that the pantry cannot change between
// reading one recipe and the next. In the filter, ?1 is the user.
func (a *Account) recipes(ctx context.Context, filter string, args ...any) ([]kitchen.Recipe, error) {
	return query(ctx, a.store.db, func(rows *sql.Rows) (kitchen.Recipe, error) {
		var r kitchen.Recipe
		var steps, ingredients string
		if err := rows.Scan(&r.ID, &r.Title, &r.Description, &r.Minutes, &r.Servings, &r.Own, &r.Selected, &steps, &ingredients); err != nil {
			return r, err
		}
		return r, errors.Join(
			json.Unmarshal([]byte(steps), &r.Steps),
			json.Unmarshal([]byte(ingredients), &r.Ingredients),
		)
	}, `
		SELECT r.id, r.title, r.description, r.minutes, r.servings,
			r.user_id IS NOT NULL, s.recipe_id IS NOT NULL, r.steps,
			(SELECT json_group_array(json_object(
				'text', ri.text, 'name', ri.name, 'quantity', ri.quantity, 'unit', ri.unit,
				'ingredient', i.name, 'ingredientId', i.id, 'category', i.category,
				'optional', json(iif(ri.optional, 'true', 'false')),
				'custom', json(iif(i.user_id IS NULL, 'false', 'true')),
				'inPantry', json(iif(p.ingredient_id IS NULL, 'false', 'true'))
			) ORDER BY ri.position)
			FROM recipe_ingredients ri
			JOIN ingredients i ON i.id = ri.ingredient_id
			LEFT JOIN pantry p ON p.ingredient_id = i.id AND p.user_id = ?1
			WHERE ri.recipe_id = r.id)
		FROM recipes r LEFT JOIN selected_recipes s ON s.recipe_id = r.id AND s.user_id = ?1
		WHERE `+filter+` ORDER BY r.title, r.id`, append([]any{a.id}, args...)...)
}

// CreateRecipe adds a recipe that only this account can see.
func (a *Account) CreateRecipe(ctx context.Context, d kitchen.Draft) (kitchen.Recipe, error) {
	return a.writeRecipe(ctx, rand.Text(), d, false)
}

// UpdateRecipe replaces one of the account's own recipes. It returns
// ErrNotFound for any other recipe, including those from the catalog.
func (a *Account) UpdateRecipe(ctx context.Context, id string, d kitchen.Draft) (kitchen.Recipe, error) {
	return a.writeRecipe(ctx, id, d, true)
}

func (a *Account) writeRecipe(ctx context.Context, id string, d kitchen.Draft, mustExist bool) (kitchen.Recipe, error) {
	d, lines, err := d.Clean()
	if err != nil {
		return kitchen.Recipe{}, err
	}
	err = a.store.inTx(ctx, func(tx *sql.Tx) error {
		if mustExist {
			var own bool
			err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM recipes WHERE id = ? AND user_id = ?)", id, a.id).Scan(&own)
			if err != nil {
				return err
			}
			if !own {
				return ErrNotFound
			}
		}
		if err := saveRecipe(ctx, tx, a.id, id, d, lines); err != nil {
			return err
		}
		return a.deleteUnused(ctx, tx)
	})
	if err != nil {
		return kitchen.Recipe{}, err
	}
	return a.Recipe(ctx, id)
}

// saveRecipe creates or replaces a recipe. The draft must be clean, and an
// existing recipe with this ID must belong to the user.
func saveRecipe(ctx context.Context, tx *sql.Tx, userID int64, id string, d kitchen.Draft, lines []kitchen.Line) error {
	steps, err := json.Marshal(d.Steps)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO recipes (id, user_id, title, description, minutes, servings, steps) VALUES (?, nullif(?, 0), ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET title = excluded.title, description = excluded.description,
			minutes = excluded.minutes, servings = excluded.servings, steps = excluded.steps`,
		id, userID, d.Title, d.Description, d.Minutes, d.Servings, string(steps)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM recipe_ingredients WHERE recipe_id = ?", id); err != nil {
		return err
	}
	for i, line := range lines {
		ingredientID, err := resolve(ctx, tx, userID, line.Name)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO recipe_ingredients (recipe_id, position, ingredient_id, text, name, quantity, unit, optional)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			id, i, ingredientID, line.Text, line.Name, line.Quantity, line.Unit, line.Optional); err != nil {
			return err
		}
	}
	return nil
}

// DeleteRecipe deletes one of the account's own recipes. It returns ErrNotFound
// for any other recipe, including those from the catalog.
func (a *Account) DeleteRecipe(ctx context.Context, id string) error {
	return a.store.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM recipes WHERE id = ? AND user_id = ?", id, a.id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, ErrNotFound)
		}
		return a.deleteUnused(ctx, tx)
	})
}

// Select adds a recipe to the selection. It returns ErrNotFound if the user
// cannot see such a recipe.
func (a *Account) Select(ctx context.Context, recipeID string) error {
	if _, err := a.Recipe(ctx, recipeID); err != nil {
		return err
	}
	_, err := a.store.db.ExecContext(ctx, "INSERT OR IGNORE INTO selected_recipes (user_id, recipe_id) VALUES (?, ?)", a.id, recipeID)
	return err
}

// Deselect takes a recipe out of the selection. Deselecting a recipe that is
// not selected is not an error.
func (a *Account) Deselect(ctx context.Context, recipeID string) error {
	_, err := a.store.db.ExecContext(ctx, "DELETE FROM selected_recipes WHERE user_id = ? AND recipe_id = ?", a.id, recipeID)
	return err
}

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/daniellippross/curly-spork/internal/kitchen"
)

// Ingredients lists the catalog's ingredients and the account's own, by name.
func (a *Account) Ingredients(ctx context.Context) ([]kitchen.Ingredient, error) {
	return query(ctx, a.store.db, func(rows *sql.Rows) (kitchen.Ingredient, error) {
		var in kitchen.Ingredient
		var aliases string
		if err := rows.Scan(&in.ID, &in.Name, &in.Category, &aliases); err != nil {
			return in, err
		}
		return in, json.Unmarshal([]byte(aliases), &in.Aliases)
	}, `
		SELECT i.id, i.name, i.category, (
			SELECT json_group_array(a.name ORDER BY a.name) FROM ingredient_aliases a WHERE a.ingredient_id = i.id
		) FROM ingredients i WHERE i.user_id IS NULL OR i.user_id = ? ORDER BY i.name`, a.id)
}

const pantryQuery = `
	SELECT i.id, i.name, i.category, i.user_id IS NOT NULL, (
		SELECT count(DISTINCT r.id) FROM recipe_ingredients ri JOIN recipes r ON r.id = ri.recipe_id
		WHERE ri.ingredient_id = i.id AND (r.user_id IS NULL OR r.user_id = ?1)
	)
	FROM pantry p JOIN ingredients i ON i.id = p.ingredient_id
	WHERE p.user_id = ?1 `

func scanPantryItem(rows *sql.Rows) (p kitchen.PantryItem, err error) {
	return p, rows.Scan(&p.ID, &p.Name, &p.Category, &p.Custom, &p.RecipeCount)
}

// Pantry lists what the user has at home, by category and name.
func (a *Account) Pantry(ctx context.Context) ([]kitchen.PantryItem, error) {
	return query(ctx, a.store.db, scanPantryItem, pantryQuery+"ORDER BY i.category, i.name", a.id)
}

// AddToPantry records that the user has an ingredient. The name can be any
// spelling or alias; the result carries the name it is known by. Names the
// catalog does not know become ingredients of the account's own. Adding
// something twice is not an error.
func (a *Account) AddToPantry(ctx context.Context, name string) (item kitchen.PantryItem, err error) {
	name = strings.ToLower(strings.Join(strings.Fields(name), " "))
	if err := kitchen.CheckName(name); err != nil {
		return item, err
	}
	err = a.store.inTx(ctx, func(tx *sql.Tx) error {
		item, err = a.addToPantry(ctx, tx, name)
		return err
	})
	return item, err
}

func (a *Account) addToPantry(ctx context.Context, tx *sql.Tx, name string) (kitchen.PantryItem, error) {
	id, err := resolve(ctx, tx, a.id, name)
	if err != nil {
		return kitchen.PantryItem{}, err
	}
	// An ingredient of the user's own goes by the name they last gave it here,
	// not the one from whichever recipe mentioned it first.
	if _, err := tx.ExecContext(ctx, "UPDATE ingredients SET name = ? WHERE id = ? AND user_id = ?", name, id, a.id); err != nil {
		return kitchen.PantryItem{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO pantry (user_id, ingredient_id) VALUES (?, ?)", a.id, id); err != nil {
		return kitchen.PantryItem{}, err
	}
	items, err := query(ctx, tx, scanPantryItem, pantryQuery+"AND i.id = ?2", a.id, id)
	if err != nil {
		return kitchen.PantryItem{}, err
	}
	return items[0], nil
}

// RemoveFromPantry records that the user has run out of an ingredient.
// Removing something that is not there is not an error.
func (a *Account) RemoveFromPantry(ctx context.Context, ingredientID int64) error {
	return a.store.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM pantry WHERE user_id = ? AND ingredient_id = ?", a.id, ingredientID); err != nil {
			return err
		}
		return a.deleteUnused(ctx, tx)
	})
}

func (a *Account) deleteUnused(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, deleteUnusedCustom+" AND user_id = ?", a.id)
	return err
}

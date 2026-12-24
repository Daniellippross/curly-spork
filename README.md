# curly-spork

An app to store and suggest recipes based on ingredients you have!

- **Pantry**: keep track of the ingredients you have at home. Plurals and other
  names are understood, so "Spring Onions" and "scallion" are the same thing.
- **Recipes**: suggestions from the built-in recipes, best fit first, showing
  what you are missing for each.
- **Shopping**: select the recipes you want to cook and get one combined list of
  what is missing. Tick an item off and it moves to your pantry.

## Run it

You need [Go](https://go.dev/dl/) 1.26 or newer.

```bash
go run .
```

Then open <http://localhost:8080>.

| Flag    | Default                                              | Meaning                           |
| ------- | ---------------------------------------------------- | --------------------------------- |
| `-addr` | `localhost:8080`                                     | Address to listen on              |
| `-db`   | `curly-spork/pantry.db` in your user config directory | Where the SQLite database is kept |

To use it from your phone on the same network, listen on every interface with
`go run . -addr :8080` and open `http://<your computer's IP>:8080`. There is no
login: anyone who can reach that address can see and change the pantry, so do
not expose it to the internet.

`go build` produces a single file with the web page and the recipes inside.

## Add recipes

Edit [`internal/catalog/recipes.json`](internal/catalog/recipes.json) and
restart. The database is brought in line with the file every time the app
starts; your pantry and selected recipes are kept.

Recipes refer to ingredients by their name in
[`ingredients.json`](internal/catalog/ingredients.json), which also lists the
other names each one goes by. An ingredient without a quantity is "to taste",
and an `optional` one never counts as missing. `go test ./internal/catalog`
checks both files for mistakes.

## How it fits together

| Path               | What it does                                                       |
| ------------------ | ------------------------------------------------------------------ |
| `main.go`          | Flags, startup and shutdown                                        |
| `internal/kitchen` | The rules: matching names, ranking recipes, combining a shopping list |
| `internal/catalog` | The built-in ingredients and recipes                               |
| `internal/store`   | The SQLite database                                                |
| `internal/server`  | The JSON API, and the web page in `web/`                           |

Run the tests with `go test ./...`.

## API

The web page has no private access to anything: it is a client of this API, and
an iOS app can be another. Lists come back as `{"items": [...]}` and errors as
`{"error": "..."}`.

| Request                           | Does                                                             |
| --------------------------------- | ---------------------------------------------------------------- |
| `GET /api/v1/ingredients`         | Every known ingredient and its other names, for autocomplete      |
| `GET /api/v1/pantry`              | What is at home                                                  |
| `POST /api/v1/pantry`             | Add an ingredient: `{"name": "eggs"}`                            |
| `DELETE /api/v1/pantry/{id}`      | Remove an ingredient                                             |
| `GET /api/v1/suggestions?q=`      | Recipes that use something from the pantry, best fit first       |
| `GET /api/v1/recipes?q=`          | All recipes, best fit first                                      |
| `GET /api/v1/recipes/{id}`        | One recipe, with each ingredient checked against the pantry      |
| `GET /api/v1/selection`           | The selected recipes                                             |
| `PUT /api/v1/selection/{id}`      | Select a recipe                                                  |
| `DELETE /api/v1/selection/{id}`   | Deselect a recipe                                                |
| `GET /api/v1/shopping-list`       | What is missing for the selected recipes, combined               |

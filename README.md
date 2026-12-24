# curly-spork

An app to store and suggest recipes based on ingredients you have!

- **Pantry**: keep track of the ingredients you have at home. Plurals and other
  names are understood, so "Spring Onions" and "scallion" are the same thing.
- **Recipes**: add your own by typing or pasting them, and get suggestions, best
  fit first, showing what you are missing for each.
- **Shopping**: select the recipes you want to cook and get one combined list of
  what is missing. Tick an item off and it moves to your pantry.
- **Accounts**: everyone logs in to their own pantry, recipes and shopping list,
  and nobody sees anyone else's.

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
`go run . -addr :8080` and open `http://<your computer's IP>:8080`. Anyone who
can reach that address can create an account.

`go build` produces a single file with the web page inside.

### Before putting it on the internet

- Serve it over HTTPS, for example behind a proxy such as Caddy. Without it,
  passwords travel unprotected. The proxy should send `X-Forwarded-Proto`, which
  marks the session cookie as HTTPS-only.
- Login attempts are limited per network address. Behind a proxy every visitor
  has the proxy's address, so they share one limit.
- Email addresses are not verified, and there is no way to reset or change a
  password yet.

## How recipes are read

Ingredients are written one per line, the way they appear in most recipes:

```
200 g spaghetti
2 large cloves garlic, crushed
1 (14 oz) can chopped tomatoes
salt to taste
parsley (optional)
```

The app works out the amount, the unit and the ingredient. Text after a comma or
in brackets is only shown, and lines that say "optional" never count as missing.
Amounts add up on the shopping list when their units match, and are never
converted.

[`ingredients.json`](internal/catalog/ingredients.json) lists the ingredients the
app knows and the other names each one goes by; that is how spaghetti counts as
pasta. Anything else still works, but only matches the same name.

## Seed recipes for everyone

Recipes in [`recipes.json`](internal/catalog/recipes.json) are visible to every
account, and nobody can edit them in the app. The file is empty for now. An entry
looks like this:

```json
{
  "id": "garlic-toast",
  "title": "Garlic Toast",
  "description": "Better than it has any right to be.",
  "minutes": 10,
  "servings": 2,
  "ingredients": ["4 slices bread", "2 tbsp butter, soft", "1 clove garlic, crushed"],
  "steps": ["Mix the butter and garlic.", "Toast the bread and spread it."]
}
```

Every ingredient has to be in `ingredients.json`, and an `id` should never
change. `go test ./internal/catalog` checks both files for mistakes. The database
is brought in line with them each time the app starts; accounts, pantries and
people's own recipes are kept.

## How it fits together

| Path               | What it does                                                       |
| ------------------ | ------------------------------------------------------------------ |
| `main.go`          | Flags, startup and shutdown                                        |
| `internal/kitchen` | The rules: reading ingredient lines, matching names, ranking recipes, combining a shopping list |
| `internal/auth`    | Checking and hashing email addresses and passwords                 |
| `internal/catalog` | The ingredients the app knows, and recipes for every account       |
| `internal/store`   | The SQLite database                                                |
| `internal/server`  | The JSON API, and the web page in `web/`                           |

Run the tests with `go test ./...`.

## API

The web page has no private access to anything: it is a client of this API, and
an iOS app can be another. Lists come back as `{"items": [...]}` and errors as
`{"error": "..."}`.

Signing up or logging in sets a session cookie, which lasts for 30 days after the
last visit. `URLSession` on iOS stores and sends it like a browser does. Without
it, everything but signing up, logging in and logging out answers 401.

| Request                           | Does                                                             |
| --------------------------------- | ---------------------------------------------------------------- |
| `POST /api/v1/accounts`           | Sign up: `{"email": "...", "password": "..."}`                   |
| `POST /api/v1/session`            | Log in, with the same body                                       |
| `GET /api/v1/session`             | Who is logged in                                                 |
| `DELETE /api/v1/session`          | Log out                                                          |
| `GET /api/v1/ingredients`         | Every known ingredient and its other names, for autocomplete      |
| `GET /api/v1/pantry`              | What is at home                                                  |
| `POST /api/v1/pantry`             | Add an ingredient: `{"name": "eggs"}`                            |
| `DELETE /api/v1/pantry/{id}`      | Remove an ingredient                                             |
| `GET /api/v1/suggestions?q=`      | Recipes that use something from the pantry, best fit first       |
| `GET /api/v1/recipes?q=`          | All recipes, best fit first                                      |
| `POST /api/v1/recipes`            | Add a recipe, written like a seed recipe without the `id`        |
| `PUT /api/v1/recipes/{id}`        | Replace one of your own recipes, with the same body              |
| `DELETE /api/v1/recipes/{id}`     | Delete one of your own recipes                                   |
| `GET /api/v1/recipes/{id}`        | One recipe, with each ingredient checked against the pantry      |
| `GET /api/v1/selection`           | The selected recipes                                             |
| `PUT /api/v1/selection/{id}`      | Select a recipe                                                  |
| `DELETE /api/v1/selection/{id}`   | Deselect a recipe                                                |
| `GET /api/v1/shopping-list`       | What is missing for the selected recipes, combined               |

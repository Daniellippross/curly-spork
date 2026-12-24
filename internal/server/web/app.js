// The web client. It talks only to /api/v1 and keeps no state of its own beyond
// what is on screen: after every change it reloads the lists and redraws them.

const $ = (selector) => document.querySelector(selector);

// Handy to add in one tap, because nearly every recipe needs some of them.
const BASICS = ['salt', 'black pepper', 'olive oil', 'vegetable oil', 'butter', 'garlic', 'onion', 'flour', 'sugar'];

// ---------- API ----------

async function api(method, path, body) {
  let res;
  try {
    res = await fetch('/api/v1/' + path, {
      method,
      headers: body && { 'Content-Type': 'application/json' },
      body: body && JSON.stringify(body),
    });
  } catch {
    throw new Error("Can't reach Curly Spork. Is it still running?");
  }
  if (res.status === 204) return null;
  const data = await res.json();
  if (!res.ok) throw Object.assign(new Error(data.error), { status: res.status });
  return data;
}

// API errors are phrases; this makes them read as sentences.
const sentence = (text) => text[0].toUpperCase() + text.slice(1) + (/[.?!]$/.test(text) ? '' : '.');

const list = async (path) => (await api('GET', path)).items;
const addToPantry = (name) => api('POST', 'pantry', { name });
const removeFromPantry = (id) => api('DELETE', `pantry/${id}`);

// ---------- Drawing helpers ----------

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(props)) {
    if (name.startsWith('on')) node.addEventListener(name.slice(2), value);
    else if (value === true) node.setAttribute(name, '');
    else if (value !== false && value != null) node.setAttribute(name, value);
  }
  node.append(...children.flat().filter((child) => child != null && child !== false));
  return node;
}

function groupBy(items, key) {
  const groups = new Map();
  for (const item of items) {
    const k = key(item);
    if (!groups.has(k)) groups.set(k, []);
    groups.get(k).push(item);
  }
  return [...groups];
}

const group = (title, ...content) => el('div', { class: 'group' }, el('h3', {}, title), ...content);

const FRACTIONS = { 0.25: '¼', 0.5: '½', 0.75: '¾' };
const PLURALS = {
  cup: 'cups', pint: 'pints', quart: 'quarts', clove: 'cloves', can: 'cans', jar: 'jars', packet: 'packets',
  slice: 'slices', piece: 'pieces', stick: 'sticks', stalk: 'stalks', sprig: 'sprigs', bunch: 'bunches',
  leaf: 'leaves', handful: 'handfuls', pinch: 'pinches', dash: 'dashes',
};

function amount({ quantity, unit = '' }) {
  if (!quantity) return '';
  if (quantity >= 1000 && (unit === 'g' || unit === 'ml')) {
    quantity /= 1000;
    unit = unit === 'g' ? 'kg' : 'l';
  }
  const whole = Math.floor(quantity);
  const fraction = FRACTIONS[quantity - whole];
  const number = fraction ? (whole || '') + fraction : String(Math.round(quantity * 100) / 100);
  const name = quantity > 1 ? PLURALS[unit] ?? unit : unit;
  return name ? `${number} ${name}` : number;
}

// Replaces the content of a container without dropping keyboard focus: a
// control with the same data-focus gets it back, else the fallback does.
function redraw(container, fallback, ...content) {
  const active = document.activeElement;
  const hadFocus = active !== container && container.contains(active);
  const key = active?.dataset.focus;
  container.replaceChildren(...content.flat().filter(Boolean));
  if (!hadFocus) return;
  const again = key && container.querySelector(`[data-focus="${CSS.escape(key)}"]`);
  (again || fallback).focus({ preventScroll: true });
}

let toastTimer;
function toast(message, undo) {
  const box = $('#toast');
  box.replaceChildren(message);
  if (undo) box.append(el('button', { type: 'button', onclick: () => { box.replaceChildren(); change(undo); } }, 'Undo'));
  // An open dialog covers everything outside it, so the message moves inside.
  ($('dialog[open]') ?? document.body).append(box);
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => box.replaceChildren(), undo ? 7000 : 4500);
}

// ---------- State ----------

let signedIn = null; // email address of the account on screen
let openRecipe = null; // id of the recipe shown in the dialog
let latest = 0;

// The session ended, here or on the server. Reloading drops everything that
// was on screen and brings up the login form.
function handleError(err) {
  if (err.status === 401) location.reload();
  else toast(sentence(err.message));
}

async function refresh() {
  const turn = ++latest;
  const show = $('input[name=show]:checked').value;
  const query = $('#search').value.trim();
  const [account, known, pantry, recipes, selection, shopping, recipe] = await Promise.all([
    api('GET', 'session'),
    list('ingredients'),
    list('pantry'),
    list(`${show}?q=${encodeURIComponent(query)}`),
    list('selection'),
    list('shopping-list'),
    openRecipe && api('GET', `recipes/${encodeURIComponent(openRecipe)}`),
  ]);
  if (turn !== latest) return; // a newer refresh is on its way
  if (account.email !== signedIn) return location.reload(); // another tab switched accounts
  drawKnown(known, pantry);
  drawPantry(pantry);
  drawRecipes(recipes, { show, query, emptyPantry: pantry.length === 0 });
  drawShopping(selection, shopping);
  if (recipe && recipe.id === openRecipe) drawRecipe(recipe);
}

// Runs an action, then shows the result. Every edit goes through here.
// It reports whether the action worked.
async function change(action) {
  let ok = true;
  try {
    await action();
  } catch (err) {
    ok = false;
    handleError(err);
  }
  await refresh().catch(handleError);
  return ok;
}

// A checkbox that runs an action, and flips back if the action fails, so that
// a tick always means the change was saved.
function checkbox(props, action) {
  return el('input', {
    type: 'checkbox',
    ...props,
    onchange: async ({ target }) => {
      if (!(await change(action))) target.checked = !target.checked;
    },
  });
}

const toggleSelected = (recipe) =>
  change(() => api(recipe.selected ? 'DELETE' : 'PUT', `selection/${encodeURIComponent(recipe.id)}`));

// ---------- Account ----------

let signingUp = false;

function drawLoginForm() {
  $('#welcome-title').textContent = signingUp ? 'Create an account' : 'Log in';
  $('#login-form .primary').textContent = signingUp ? 'Create account' : 'Log in';
  $('#switch-question').textContent = signingUp ? 'Already have an account?' : 'New here?';
  $('#switch-form').textContent = signingUp ? 'Log in' : 'Create an account';
  $('#password').autocomplete = signingUp ? 'new-password' : 'current-password';
  $('#password').minLength = signingUp ? 10 : 0;
  $('#password-help').hidden = !signingUp;
  $('#login-error').textContent = '';
}

$('#switch-form').addEventListener('click', () => {
  signingUp = !signingUp;
  drawLoginForm();
  $('#email').focus();
});

$('#show-password').addEventListener('change', ({ target }) => {
  $('#password').type = target.checked ? 'text' : 'password';
});

$('#login-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const button = $('#login-form .primary');
  button.disabled = true;
  $('#login-error').textContent = '';
  try {
    start(await api('POST', signingUp ? 'accounts' : 'session', { email: $('#email').value, password: $('#password').value }));
    $('#login-form').reset();
    $('#password').type = 'password';
  } catch (err) {
    $('#login-error').textContent = sentence(err.message);
    $('#password').focus();
  } finally {
    button.disabled = false;
  }
});

$('#log-out').addEventListener('click', async () => {
  try {
    await api('DELETE', 'session');
    location.reload();
  } catch (err) {
    toast(err.message);
  }
});

function start(account) {
  $('#who').textContent = account.email;
  $('#who').title = account.email;
  signedIn = account.email;
  navigate();
  change(() => {});
}

// ---------- Pantry ----------

function drawKnown(known, pantry) {
  const owned = new Set(pantry.map((item) => item.id));
  $('#known').replaceChildren(...known.filter((item) => !owned.has(item.id)).flatMap((item) => [
    el('option', { value: item.name }),
    ...item.aliases.map((alias) => el('option', { value: alias, label: `${alias} (${item.name})` })),
  ]));
}

function drawPantry(pantry) {
  const names = new Set(pantry.map((item) => item.name));
  const basics = BASICS.filter((name) => !names.has(name));
  // Names that match nothing are often typos, or something the app knows by
  // another name.
  const isUnknown = (item) => item.custom && item.recipeCount === 0;
  const unknown = pantry.filter(isUnknown).map((item) => item.name);

  redraw($('#pantry-items'), $('#pantry-title'),
    pantry.length < 12 && basics.length > 0 && el('div', { class: 'notice' },
      el('p', {}, pantry.length ? 'Got any of these basics?' : 'Start with the basics. Tap what you have:'),
      el('div', { class: 'chips' }, basics.map((name) =>
        el('button', { class: 'chip', 'data-focus': `basic-${name}`, onclick: () => change(() => addToPantry(name)) }, `+ ${name}`)))),
    unknown.length > 0 && el('p', { class: 'notice small' },
      `Not an ingredient I know: ${unknown.join(', ')}. It will only match recipes that use the same name.`),
    groupBy(pantry, (item) => item.category).map(([category, items]) => group(category,
      el('ul', { class: 'chips' }, items.map((item) =>
        el('li', { class: isUnknown(item) ? 'chip unused' : 'chip' }, item.name,
          el('button', {
            'aria-label': `Remove ${item.name}`,
            title: `Remove ${item.name}`,
            onclick: () => change(async () => {
              await removeFromPantry(item.id);
              toast(`Removed ${item.name}.`, () => addToPantry(item.name));
            }),
          }, '×')))))));
}

$('#add-form').addEventListener('submit', (event) => {
  event.preventDefault();
  const names = $('#add').value.split(',').map((name) => name.trim()).filter(Boolean);
  if (!names.length) return;
  change(async () => {
    const added = [];
    while (names.length) {
      added.push((await addToPantry(names[0])).name);
      names.shift();
      $('#add').value = names.join(', '); // on an error, what is left stays put
    }
    toast(`Added ${[...new Set(added)].join(', ')}.`);
  });
});

// ---------- Recipes ----------

function fit({ have, missing }) {
  const shown = missing.length > 5 ? missing.slice(0, 4) : missing;
  const more = missing.length - shown.length;
  return el('div', { class: 'fit small' },
    el('div', { class: 'meter', 'aria-hidden': 'true' },
      have.map(() => el('i', { class: 'have' })), missing.map(() => el('i'))),
    missing.length
      ? el('span', { class: 'missing' }, `Missing ${shown.join(', ')}${more ? ` and ${more} more` : ''}`)
      : el('span', { class: 'complete' }, 'You have everything'));
}

function selectButton(recipe) {
  return el('button', {
    class: recipe.selected ? 'primary' : 'secondary',
    'aria-pressed': String(recipe.selected),
    'aria-label': `Select ${recipe.title}`,
    'data-focus': `select-${recipe.id}`,
    onclick: () => toggleSelected(recipe),
  }, recipe.selected ? 'Selected' : 'Select');
}

const titleButton = (recipe) =>
  el('button', { class: 'link', 'data-focus': `open-${recipe.id}`, onclick: () => showRecipe(recipe.id) }, recipe.title);

const facts = ({ minutes, servings }) =>
  [minutes && `${minutes} min`, servings && `serves ${servings}`].filter(Boolean).join(', ');

function drawRecipes(recipes, { show, query, emptyPantry }) {
  const bucket = ({ missing }) =>
    missing.length === 0 ? 'Ready to cook' : missing.length <= 2 ? 'Missing one or two things' : 'Missing three or more';
  let empty;
  if (query) empty = `Nothing matches “${query}”${show === 'suggestions' ? ' among your suggestions. Try All.' : '.'}`;
  else if (show === 'recipes') empty = 'You have no recipes yet. Add your first one with New recipe.';
  else if (emptyPantry) empty = 'Add what you have at home, and the recipes that use it will show up here.';
  else empty = 'None of your recipes use what is in your pantry yet. Add one with New recipe, or choose All to see every recipe.';

  redraw($('#recipe-items'), $('#recipes-title'),
    recipes.length === 0 && el('p', { class: 'notice' }, empty),
    groupBy(recipes, bucket).map(([title, items]) => group(`${title} (${items.length})`,
      el('div', { class: 'cards' }, items.map((recipe) =>
        el('article', { class: recipe.selected ? 'card selected' : 'card' },
          el('h4', {}, titleButton(recipe)),
          facts(recipe) && el('p', { class: 'small muted' }, facts(recipe)),
          recipe.description && el('p', { class: 'small' }, recipe.description),
          el('footer', {}, fit(recipe), selectButton(recipe))))))));
}

let searchTimer;
$('#search').addEventListener('input', () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => change(() => {}), 150);
});
for (const radio of document.querySelectorAll('input[name=show]')) {
  radio.addEventListener('change', () => change(() => {}));
}

// ---------- Shopping list ----------

function drawShopping(selection, items) {
  const count = $('#shopping-count');
  count.textContent = items.length;
  count.hidden = items.length === 0;

  if (selection.length === 0) {
    redraw($('#shopping-items'), $('#shopping-title'), el('p', { class: 'notice group' },
      'Select the recipes you want to cook, and everything you are missing for them will be listed here.'));
    return;
  }
  redraw($('#shopping-items'), $('#shopping-title'),
    group('Selected recipes', el('ul', { class: 'rows' }, selection.map((recipe) =>
      el('li', { class: 'row' },
        el('div', { class: 'what' }, titleButton(recipe), fit(recipe)),
        el('button', { class: 'secondary', 'aria-label': `Remove ${recipe.title}`, onclick: () => toggleSelected(recipe) }, 'Remove'))))),
    items.length === 0
      ? el('p', { class: 'notice' }, 'You have everything these recipes need.')
      : el('p', { class: 'group muted' }, 'Tick things off as you get them and they move to your pantry.'),
    groupBy(items, (item) => item.category).map(([category, rows]) => group(category,
      el('ul', { class: 'rows' }, rows.map((item) => el('li', {}, el('label', { class: 'row' },
        checkbox({}, async () => {
          await addToPantry(item.name);
          toast(`${item.name} is in your pantry.`, () => removeFromPantry(item.ingredientId));
        }),
        el('span', { class: 'what' }, el('span', {}, item.name), el('span', { class: 'small muted' }, item.recipes.join(', '))),
        el('span', { class: 'amount' }, item.amounts.map(amount).join(' + ')))))))));
}

// ---------- Recipe details ----------

async function showRecipe(id) {
  openRecipe = id;
  try {
    const recipe = await api('GET', `recipes/${encodeURIComponent(id)}`);
    if (openRecipe !== id) return;
    drawRecipe(recipe);
    $('#recipe').showModal();
    $('#recipe').scrollTop = 0;
  } catch (err) {
    openRecipe = null;
    toast(err.message);
  }
}

// Explains how a line was understood, where that is not obvious.
function matchNote(item) {
  if (item.custom && !item.inPantry) return 'Not an ingredient I know, so it only matches the same name in your pantry';
  if (!item.name.includes(item.ingredient) && !item.custom) return `Counts as ${item.ingredient}`;
  return null;
}

function drawRecipe(recipe) {
  const dialog = $('#recipe');
  redraw($('#recipe-content'), dialog,
    el('div', { class: 'body' },
      el('h2', { id: 'recipe-title', tabindex: '-1', autofocus: true }, recipe.title),
      facts(recipe) && el('p', { class: 'small muted' }, facts(recipe)),
      recipe.description && el('p', {}, recipe.description),
      el('h3', {}, 'Ingredients'),
      el('p', { class: 'small muted' }, 'Ticked means you have it at home.'),
      el('ul', { class: 'rows' }, recipe.ingredients.map((item, i) => el('li', {}, el('label', { class: 'row' },
        checkbox({ checked: item.inPantry, 'data-focus': `have-${i}` },
          () => (item.inPantry ? removeFromPantry(item.ingredientId) : addToPantry(item.name))),
        el('span', { class: 'what' },
          el('span', { class: item.inPantry || item.optional ? '' : 'missing' }, item.text),
          matchNote(item) && el('span', { class: 'small muted' }, matchNote(item))))))),
      recipe.steps.length > 0 && el('h3', {}, 'Method'),
      recipe.steps.length > 0 && el('ol', {}, recipe.steps.map((step) => el('li', {}, step)))),
    el('div', { class: 'actions' },
      recipe.own && el('button', { class: 'secondary danger', onclick: () => deleteRecipe(recipe) }, 'Delete'),
      recipe.own && el('button', { class: 'secondary', onclick: () => editRecipe(recipe) }, 'Edit'),
      el('span', { class: 'gap' }),
      el('button', { class: 'secondary', 'data-focus': 'close', onclick: () => dialog.close() }, 'Close'),
      selectButton(recipe)));
}

async function deleteRecipe(recipe) {
  if (!confirm(`Delete “${recipe.title}”? This can't be undone.`)) return;
  await change(async () => {
    await api('DELETE', `recipes/${encodeURIComponent(recipe.id)}`);
    $('#recipe').close();
    openRecipe = null; // the close event comes too late for the refresh
    toast(`Deleted ${recipe.title}.`);
  });
}

$('#recipe').addEventListener('close', () => {
  openRecipe = null;
  document.body.append($('#toast'));
});
$('#recipe').addEventListener('click', (event) => {
  if (event.target === event.currentTarget) event.currentTarget.close(); // a click on the backdrop
});

// ---------- Recipe editor ----------

const FIELDS = ['title', 'minutes', 'servings', 'description', 'ingredients', 'steps'];
let editing = null; // id of the recipe being edited, or null for a new one
let original = ''; // the form as it was opened, to notice unsaved changes

const formText = () => JSON.stringify(FIELDS.map((name) => $(`#${name}`).value));

function editRecipe(recipe) {
  editing = recipe?.id ?? null;
  $('#editor-title').textContent = recipe ? 'Edit recipe' : 'New recipe';
  $('#title').value = recipe?.title ?? '';
  $('#minutes').value = recipe?.minutes || '';
  $('#servings').value = recipe?.servings || '';
  $('#description').value = recipe?.description ?? '';
  $('#ingredients').value = recipe?.ingredients.map((item) => item.text).join('\n') ?? '';
  $('#steps').value = recipe?.steps.join('\n') ?? '';
  $('#recipe-error').textContent = '';
  original = formText();
  $('#recipe').close();
  $('#editor').showModal();
  $('#editor').scrollTop = 0;
}

// Asks before throwing away what was typed.
function closeEditor() {
  if (formText() === original || confirm('Discard your changes?')) $('#editor').close();
}

$('#new-recipe').addEventListener('click', () => editRecipe(null));
$('#cancel-recipe').addEventListener('click', closeEditor);
// Browsers let a second Escape through even if the first was refused, so the
// key is handled before it gets that far, wherever the focus is. "cancel"
// covers the back gesture.
document.addEventListener('keydown', (event) => {
  if (event.key !== 'Escape' || !$('#editor').open) return;
  event.preventDefault();
  closeEditor();
});
$('#editor').addEventListener('cancel', (event) => {
  event.preventDefault();
  closeEditor();
});
$('#editor').addEventListener('close', () => document.body.append($('#toast')));

$('#recipe-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const button = $('#recipe-form .primary');
  const lines = (name) => $(`#${name}`).value.split('\n');
  button.disabled = true;
  $('#recipe-error').textContent = '';
  try {
    const saved = await api(editing ? 'PUT' : 'POST', editing ? `recipes/${encodeURIComponent(editing)}` : 'recipes', {
      title: $('#title').value,
      minutes: Math.round($('#minutes').value),
      servings: Math.round($('#servings').value),
      description: $('#description').value,
      ingredients: lines('ingredients'),
      steps: lines('steps'),
    });
    $('#editor').close();
    // A new recipe may not be among the suggestions, so show them all.
    if (!editing) $('input[name=show][value=recipes]').checked = true;
    $('#search').value = '';
    await showRecipe(saved.id);
    change(() => {});
  } catch (err) {
    // Whatever went wrong, keep the form open: it holds the user's work.
    $('#recipe-error').textContent = err.status === 401
      ? 'You were logged out. Log in again in another tab, then save.'
      : sentence(err.message);
  } finally {
    button.disabled = false; // disabling it took the focus away
    if ($('#editor').open) button.focus();
  }
});

// ---------- Navigation ----------

function navigate() {
  if (!signedIn) return;
  const view = ['pantry', 'recipes', 'shopping'].find((name) => location.hash === `#${name}`) ?? 'pantry';
  document.body.dataset.view = view;
  for (const link of document.querySelectorAll('nav a')) {
    if (link.hash === `#${view}`) link.setAttribute('aria-current', 'page');
    else link.removeAttribute('aria-current');
  }
  window.scrollTo(0, 0);
}
window.addEventListener('hashchange', navigate);

// Pick up changes made on another device when coming back to this one.
document.addEventListener('visibilitychange', () => {
  if (signedIn && !document.hidden && !$('#editor').open) change(() => {});
});

try {
  start(await api('GET', 'session'));
} catch (err) {
  document.body.dataset.view = 'welcome';
  if (err.status !== 401) $('#login-error').textContent = err.message;
}

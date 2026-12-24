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
  if (!res.ok) throw new Error(data.error);
  return data;
}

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
const PLURALS = { can: 'cans', clove: 'cloves', slice: 'slices', handful: 'handfuls', pinch: 'pinches', leaf: 'leaves' };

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
  if (undo) box.append(el('button', { onclick: () => { box.replaceChildren(); change(undo); } }, 'Undo'));
  // An open dialog covers everything outside it, so the message moves inside.
  ($('#recipe').open ? $('#recipe') : document.body).append(box);
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => box.replaceChildren(), undo ? 7000 : 4500);
}

// ---------- State ----------

let openRecipe = null; // id of the recipe shown in the dialog
let latest = 0;

async function refresh() {
  const turn = ++latest;
  const show = $('input[name=show]:checked').value;
  const query = $('#search').value.trim();
  const [known, pantry, recipes, selection, shopping, recipe] = await Promise.all([
    list('ingredients'),
    list('pantry'),
    list(`${show}?q=${encodeURIComponent(query)}`),
    list('selection'),
    list('shopping-list'),
    openRecipe && api('GET', `recipes/${encodeURIComponent(openRecipe)}`),
  ]);
  if (turn !== latest) return; // a newer refresh is on its way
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
    toast(err.message);
  }
  await refresh().catch((err) => toast(err.message));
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
  const unused = pantry.filter((item) => item.recipeCount === 0).map((item) => item.name);

  redraw($('#pantry-items'), $('#pantry-title'),
    pantry.length < 12 && basics.length > 0 && el('div', { class: 'notice' },
      el('p', {}, pantry.length ? 'Got any of these basics?' : 'Start with the basics. Tap what you have:'),
      el('div', { class: 'chips' }, basics.map((name) =>
        el('button', { class: 'chip', 'data-focus': `basic-${name}`, onclick: () => change(() => addToPantry(name)) }, `+ ${name}`)))),
    unused.length > 0 && el('p', { class: 'notice small' },
      `No recipe uses ${unused.join(', ')}. If that's unexpected, try another name for it.`),
    groupBy(pantry, (item) => item.category).map(([category, items]) => group(category,
      el('ul', { class: 'chips' }, items.map((item) =>
        el('li', { class: item.recipeCount ? 'chip' : 'chip unused' }, item.name,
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

const facts = (recipe) => `${recipe.minutes} min, serves ${recipe.servings}`;

function drawRecipes(recipes, { show, query, emptyPantry }) {
  const bucket = ({ missing }) =>
    missing.length === 0 ? 'Ready to cook' : missing.length <= 2 ? 'Missing one or two things' : 'Missing three or more';
  let empty;
  if (query) empty = `Nothing matches “${query}”${show === 'suggestions' ? ' among your suggestions. Try All.' : '.'}`;
  else if (emptyPantry) empty = 'Add what you have at home and recipes that use it will show up here. To browse everything, choose All.';
  else empty = 'No recipe uses what is in your pantry yet. Add a few more ingredients, or choose All to browse.';

  redraw($('#recipe-items'), $('#recipes-title'),
    recipes.length === 0 && el('p', { class: 'notice' }, empty),
    groupBy(recipes, bucket).map(([title, items]) => group(`${title} (${items.length})`,
      el('div', { class: 'cards' }, items.map((recipe) =>
        el('article', { class: recipe.selected ? 'card selected' : 'card' },
          el('h4', {}, titleButton(recipe)),
          el('p', { class: 'small muted' }, facts(recipe)),
          el('p', { class: 'small' }, recipe.description),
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

function drawRecipe(recipe) {
  const dialog = $('#recipe');
  const title = el('h2', { id: 'recipe-title', tabindex: '-1', autofocus: true }, recipe.title);
  redraw($('#recipe-content'), dialog,
    el('div', { class: 'body' },
      title,
      el('p', { class: 'small muted' }, facts(recipe)),
      el('p', {}, recipe.description),
      el('h3', {}, 'Ingredients'),
      el('p', { class: 'small muted' }, 'Ticked means you have it at home.'),
      el('ul', { class: 'rows' }, recipe.ingredients.map((item) => el('li', {}, el('label', { class: 'row' },
        checkbox({ checked: item.inPantry, 'data-focus': `have-${item.ingredientId}` },
          () => (item.inPantry ? removeFromPantry(item.ingredientId) : addToPantry(item.name))),
        el('span', { class: 'what' },
          el('span', { class: item.inPantry || item.optional ? '' : 'missing' }, item.name),
          (item.note || item.optional) && el('span', { class: 'small muted' },
            [item.note, item.optional && 'optional'].filter(Boolean).join(', '))),
        el('span', { class: 'amount' }, amount(item) || el('span', { class: 'muted' }, 'to taste')))))),
      el('h3', {}, 'Method'),
      el('ol', {}, recipe.steps.map((step) => el('li', {}, step)))),
    el('div', { class: 'actions' },
      el('button', { class: 'secondary', 'data-focus': 'close', onclick: () => dialog.close() }, 'Close'),
      selectButton(recipe)));
}

$('#recipe').addEventListener('close', () => {
  openRecipe = null;
  document.body.append($('#toast'));
});
$('#recipe').addEventListener('click', (event) => {
  if (event.target === event.currentTarget) event.currentTarget.close(); // a click on the backdrop
});

// ---------- Navigation ----------

function navigate() {
  const view = ['pantry', 'recipes', 'shopping'].find((name) => location.hash === `#${name}`) ?? 'pantry';
  document.body.dataset.view = view;
  for (const link of document.querySelectorAll('nav a')) {
    if (link.hash === `#${view}`) link.setAttribute('aria-current', 'page');
    else link.removeAttribute('aria-current');
  }
  window.scrollTo(0, 0);
}
window.addEventListener('hashchange', navigate);
navigate();

// Pick up changes made on another device when coming back to this one.
document.addEventListener('visibilitychange', () => {
  if (!document.hidden) change(() => {});
});
change(() => {});

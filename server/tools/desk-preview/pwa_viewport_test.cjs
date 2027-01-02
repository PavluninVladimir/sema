const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const { runInNewContext } = require('node:vm');

const app = readFileSync('internal/web/static/app.js', 'utf8');
const code = app.slice(app.indexOf('// В портретной iPhone PWA'), app.indexOf('// повернули телефон'));

function simulate({ standalone = true, userAgent = 'iPhone', clientHeight = 872 } = {}) {
  const shell = { style: { height: '' } };
  const properties = new Map();
  const root = { clientHeight, style: { setProperty: properties.set.bind(properties), removeProperty: properties.delete.bind(properties) } };
  const listeners = new Map();
  const state = { wide: false, portrait: true };
  const viewport = { height: clientHeight, offsetTop: 0, scale: 1, addEventListener: (name, fn) => listeners.set(`viewport:${name}`, fn) };
  const document = { documentElement: root, activeElement: null, getElementById: () => shell,
    addEventListener: (name, fn) => listeners.set(`document:${name}`, fn) };
  runInNewContext(code, {
    document, navigator: { standalone, userAgent }, phone: () => !state.wide,
    requestAnimationFrame: (fn) => fn(),
    window: { visualViewport: viewport, screen: { height: 932 },
      matchMedia: () => ({ get matches() { return state.portrait; } }),
      addEventListener: (name, fn) => listeners.set(`window:${name}`, fn) },
  });
  return { shell, properties, root, listeners, state, viewport, document };
}

test('fills the missing strip on a portrait standalone iPhone', () => {
  const { shell, properties } = simulate();
  assert.equal(shell.style.height, '932px');
  assert.equal(properties.get('--pwa-bottom'), '-60px');
});

test('clears the correction for editing, keyboard, pinch zoom and rotation', () => {
  const { shell, properties, listeners, state, viewport, document } = simulate();
  const resize = listeners.get('viewport:resize');
  const assertCleared = () => {
    assert.equal(shell.style.height, '');
    assert.equal(properties.has('--pwa-bottom'), false);
  };
  document.activeElement = { matches: () => true };
  listeners.get('document:focusin')();
  assertCleared();
  document.activeElement = null;
  viewport.height = 520;
  resize();
  assertCleared();
  viewport.height = 872;
  resize();
  assert.equal(shell.style.height, '932px');
  viewport.scale = 1.2;
  resize();
  assertCleared();
  viewport.scale = 1;
  state.portrait = false;
  listeners.get('window:resize')();
  assertCleared();
});

test('leaves Safari, iPad and a full-height viewport alone', () => {
  for (const options of [{ standalone: false }, { userAgent: 'iPad' }, { clientHeight: 932 }]) {
    const { shell, properties } = simulate(options);
    assert.equal(shell.style.height, '');
    assert.equal(properties.has('--pwa-bottom'), false);
  }
});

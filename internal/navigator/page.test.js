'use strict';
// Runs the embedded page script against a small fake DOM. Run: node --test internal/navigator/page.test.js
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, 'page.js'), 'utf8');

const setup = (hash, elements = []) => {
  const page = { location: { hash }, wentBack: 0, body: { name: 'body' } };
  const document = {
    body: page.body,
    activeElement: page.body,
    querySelectorAll: (selector) => {
      const parts = [...selector.matchAll(/class\*="([^"]+)"/g)].map((m) => m[1]);
      return page.elements.filter((el) => parts.every((part) => el.className.includes(part)));
    },
  };
  page.elements = elements.map(({ className, top = 100, hidden = false, inNavBar = false }) => ({
    className,
    getBoundingClientRect: () => ({ width: 10, height: 10, top, bottom: top + 10 }),
    checkVisibility: () => !hidden,
    closest: () => (inNavBar ? {} : null),
    focus() { document.activeElement = this; },
  }));
  page.document = document;
  const history = { back: () => page.wentBack++ };
  const context = vm.createContext({ document, history, location: page.location, innerHeight: 1000 });
  page.call = (op) => JSON.parse(vm.runInContext(`JSON.stringify((${source})(${JSON.stringify(op)}))`, context));
  return page;
};

test('highlight: starts at visible content, best match first', () => {
  const page = setup('#/', [
    { className: 'menu-toggle-a', inNavBar: true },
    { className: 'toggle-button-a' },
    { className: 'meta-item-link-a', hidden: true },
    { className: 'meta-item-link-b', top: 5000 },
    { className: 'meta-item-link-c' },
  ]);
  assert.deepEqual(page.call('highlight'), { highlighted: true });
  assert.equal(page.document.activeElement.className, 'meta-item-link-c');
  assert.deepEqual(page.call('highlight'), { highlighted: false }, 'an existing highlight stays');
});

test('highlight: the selected episode wins over the first one', () => {
  const page = setup('#/detail/series/x', [{ className: 'video-a' }, { className: 'video-b selected-b' }]);
  page.call('highlight');
  assert.equal(page.document.activeElement.className, 'video-b selected-b');
});

test('highlight: a focus left in a hidden page is replaced', () => {
  const page = setup('#/', [{ className: 'video-a', hidden: true }, { className: 'meta-item-link-a' }]);
  page.elements[0].focus();
  assert.deepEqual(page.call('highlight'), { highlighted: true });
  assert.equal(page.document.activeElement.className, 'meta-item-link-a');
});

test('highlight: never interferes with the player, and copes with an empty page', () => {
  assert.deepEqual(setup('#/player/x', [{ className: 'meta-item-link-a' }]).call('highlight'), { highlighted: false });
  assert.deepEqual(setup('#/').call('highlight'), { highlighted: false });
});

test('back stops at the start page, home goes there', () => {
  for (const hash of ['', '#/']) {
    const page = setup(hash);
    page.call('back');
    assert.equal(page.wentBack, 0);
  }
  const page = setup('#/settings');
  page.call('back');
  assert.equal(page.wentBack, 1);
  page.call('home');
  assert.equal(page.location.hash, '#/');
});

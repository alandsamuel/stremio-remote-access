// Runs inside the Stremio page. Must stay one function expression: the Evaluator calls it with op.
(op) => {
  const HOME = '#/';
  const hash = location.hash || HOME;

  const isShown = (el) => {
    const box = el.getBoundingClientRect();
    return box.width > 0 && box.height > 0 && box.bottom > 0 && box.top < innerHeight && el.checkVisibility();
  };

  // Without a highlight the app starts at the profile menu. Start at the content instead, best match first.
  // Class names carry a build suffix, so only their readable start is used.
  const START_AT = [
    '[tabindex="0"][class*="stream-"]',
    '[tabindex="0"][class*="video-"][class*="selected-"]',
    '[tabindex="0"][class*="video-"]',
    '[tabindex="0"][class*="meta-item-link"]',
    '[tabindex="0"]',
  ];
  // Content wrappers also mention "nav-bar" in later class names, so only the first class counts.
  const NAV_BARS = '[class^="horizontal-nav-bar-"], [class^="vertical-nav-bar-"], nav';

  const highlightContent = () => {
    for (const selector of START_AT) {
      const el = [...document.querySelectorAll(selector)].find((e) => isShown(e) && !e.closest(NAV_BARS));
      if (!el) continue;
      el.focus({ focusVisible: true });
      return document.activeElement === el;
    }
    return false;
  };

  switch (op) {
    case 'highlight': {
      // The player gives the arrow keys their own meaning: seek and volume.
      if (hash.startsWith('#/player/')) return { highlighted: false };
      // The app keeps the previous page hidden, possibly with the focus still in it.
      const active = document.activeElement;
      const isHighlighted = active && active !== document.body && active.checkVisibility();
      return { highlighted: !isHighlighted && highlightContent() };
    }
    case 'back':
      // Going back from the start could leave the app.
      if (hash !== HOME) history.back();
      return {};
    case 'home':
      location.hash = HOME;
      return {};
  }
}

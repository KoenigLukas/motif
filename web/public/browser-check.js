(function () {
  var supported = false;
  try {
    supported =
      typeof Promise === 'function' &&
      typeof fetch === 'function' &&
      typeof URL === 'function' &&
      typeof AbortController === 'function' &&
      typeof CSS !== 'undefined' &&
      typeof CSS.supports === 'function' &&
      CSS.supports('selector(:focus-visible)') &&
      // Every colour is derived from two values with relative colour syntax (ADR 0124).
      CSS.supports('color', 'oklch(from red l c h)') &&
      'noModule' in document.createElement('script');
  } catch (e) {
    supported = false;
  }
  if (supported) {
    var root = document.documentElement;
    root.className = root.className ? root.className + ' motif-supported' : 'motif-supported';
  }
})();

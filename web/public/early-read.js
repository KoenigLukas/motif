// Asks for what the first page needs while the program itself still loads (ADR 0171). The program takes these
// answers in place of its own first requests (src/api/earlyAnswers.ts); without this file it asks as always.
// The release build adds the script tag (vite.config.ts), so the mock never sees these requests.
(function () {
  var path = location.pathname;
  var answers = {};
  function ask(name) {
    answers[name] = fetch('/api/v1' + name, { headers: { Accept: 'application/json' } });
    answers[name].catch(function () {});
    return answers[name];
  }
  if (typeof fetch !== 'function' || typeof Promise !== 'function') return;
  window.motifEarlyAnswers = { since: performance.now(), answers: answers };
  ask('/health/ready');
  // Pages for visitors ask for nobody.
  if (/^\/(signup|recover)(\/|$)/.test(path)) return;
  ask('/me').then(function (me) {
    if (!me.ok) return;
    ask('/playback/sessions');
    if (/^\/music\/?$/.test(path)) ask('/music');
    if (!/^\/(rooms|libraries|music)?\/?$/.test(path)) return;
    ask('/rooms');
    ask('/speaker-groups');
    ask('/speakers');
    if (path.indexOf('/libraries') === 0) ask('/libraries');
  }, function () {});
})();

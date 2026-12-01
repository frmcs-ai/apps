/* MMT IoT — UI: scroll reveal, nav state, animated stat counters, active link */
(function () {
  // year
  var y = document.getElementById('year'); if (y) y.textContent = new Date().getFullYear();

  // nav background on scroll
  var nav = document.getElementById('nav');
  function onScroll() { if (nav) nav.classList.toggle('scrolled', window.scrollY > 24); }
  onScroll(); addEventListener('scroll', onScroll, { passive: true });

  // mark active nav link by filename
  var here = (location.pathname.split('/').pop() || 'index.html');
  document.querySelectorAll('.nav-links a').forEach(function (a) {
    if (a.getAttribute('href') === here) a.classList.add('active');
  });

  var reduce = matchMedia('(prefers-reduced-motion: reduce)').matches;

  // reveal on enter
  var io = new IntersectionObserver(function (entries) {
    entries.forEach(function (e) {
      if (e.isIntersecting) { e.target.classList.add('in'); io.unobserve(e.target); animateCount(e.target); }
    });
  }, { threshold: 0.14, rootMargin: '0px 0px -8% 0px' });
  document.querySelectorAll('.reveal').forEach(function (el, i) {
    el.style.transitionDelay = (Math.min(i % 6, 5) * 0.06) + 's';
    io.observe(el);
  });

  // animated counters
  function animateCount(scope) {
    scope.querySelectorAll('[data-count]').forEach(function (el) {
      if (el.dataset.done) return; el.dataset.done = '1';
      var target = +el.getAttribute('data-count');
      if (reduce) { el.textContent = target; return; }
      var start = performance.now(), dur = 1100;
      (function step(now) {
        var p = Math.min((now - start) / dur, 1);
        var eased = 1 - Math.pow(1 - p, 3);
        el.textContent = Math.round(target * eased);
        if (p < 1) requestAnimationFrame(step);
      })(start);
    });
  }
})();

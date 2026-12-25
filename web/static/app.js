(() => {
  const $ = (s, r = document) => r.querySelector(s), $$ = (s, r = document) => [...r.querySelectorAll(s)];
  $$('[data-toggle]').forEach(b => b.onclick = () => document.getElementById(b.dataset.toggle).classList.toggle('open'));
  $$('[data-submit]').forEach(s => s.onchange = () => s.form.submit());
  $$('[data-print]').forEach(b => b.onclick = () => print());
  document.addEventListener('submit', e => { const b = e.submitter; if (b && b.dataset.confirm && !confirm(b.dataset.confirm)) e.preventDefault(); });
  const links = $$('aside nav a').filter(a => location.pathname === a.pathname || (!['/app', '/admin'].includes(a.pathname) && location.pathname.startsWith(a.pathname + '/')));
  if (links.length) links.at(-1).classList.add('on');
  if (document.body.classList.contains('app')) {
    const es = new EventSource('/app/live'); window.live = es;
    addEventListener('pagehide', () => es.close()); addEventListener('pageshow', e => { if (e.persisted) location.reload(); });
    es.addEventListener('notification', e => {
      const d = JSON.parse(e.data), u = $('#unread'); u.hidden = false; u.textContent = +(u.textContent || 0) + 1;
      const t = document.createElement('a'); t.className = 'toast'; t.textContent = d.title; t.href = d.href || '/app/notifications'; document.body.append(t); setTimeout(() => t.remove(), 6000);
    });
  }
})();

(() => {
  const form = document.getElementById('say'); if (!form) return;
  const $ = id => document.getElementById(id), log = $('log'), box = form.elements.text, mic = $('mic'), aloud = $('aloud'), hear = $('hear');
  const end = () => { log.scrollTop = log.scrollHeight; }, el = (c, t) => { const e = document.createElement('div'); e.className = c; e.textContent = t; log.append(e); end(); return e; }; end();
  aloud.checked = localStorage.getItem('aloud') === 'true'; aloud.onchange = () => { localStorage.setItem('aloud', aloud.checked); if (!aloud.checked) window.speechSynthesis?.cancel(); };
  const speak = t => { if (!aloud.checked || !window.speechSynthesis) return; speechSynthesis.cancel(); speechSynthesis.speak(new SpeechSynthesisUtterance(t)); };
  const fit = () => { box.style.height = 'auto'; box.style.height = box.scrollHeight + 'px'; }; box.addEventListener('input', fit);
  box.addEventListener('keydown', e => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); form.requestSubmit(); } });
  let busy = false;
  const send = async text => {
    if (!text.trim() || busy) return; busy = true; box.value = ''; fit(); window.speechSynthesis?.cancel();
    el('ln you', text); const out = el('ln equerry wait', 'One moment …');
    try {
      const r = await fetch('/app/talk', { method: 'POST', headers: { accept: 'application/json' }, body: new URLSearchParams({ text }) }); if (r.redirected) { location.reload(); return; }
      const d = await r.json(); out.textContent = d.error || d.reply; if (d.error) box.value = text; else speak(d.reply);
      if (d.links?.length || d.offer) { const p = document.createElement('div'); for (const l of d.links || []) { if (!l.href.startsWith('/app')) continue; const a = document.createElement('a'); a.className = 'btn small ghost'; a.href = l.href; a.textContent = l.label; p.append(a); } if (d.offer) { const b = document.createElement('button'); b.className = 'btn small ghost'; b.textContent = 'Keep it as a note'; b.onclick = () => { b.remove(); send('note: ' + text); }; p.append(b); } out.append(p); }
    } catch { out.textContent = 'The connection was lost. Your message may not have arrived.'; box.value = text; }
    out.classList.remove('wait'); busy = false; end(); fit(); box.focus();
  };
  form.addEventListener('submit', e => { e.preventDefault(); send(box.value); });
  document.querySelectorAll('.tries button').forEach(b => { b.onclick = () => send(b.textContent); });
  const Rec = window.SpeechRecognition || window.webkitSpeechRecognition; if (!Rec) { mic.disabled = true; mic.title = 'This browser has no speech recognition'; return; }
  let rec = null; mic.onclick = () => { if (rec) { rec.stop(); return; } window.speechSynthesis?.cancel(); rec = new Rec(); rec.lang = 'en-US'; rec.interimResults = true; rec.onresult = e => { const x = e.results[e.results.length - 1]; box.value = x[0].transcript; fit(); if (x.isFinal) send(box.value); }; rec.onerror = e => { hear.textContent = e.error === 'not-allowed' ? 'The microphone is blocked in this browser.' : 'I heard nothing.'; }; rec.onend = () => { rec = null; mic.classList.remove('on'); if (hear.textContent === 'Listening') hear.textContent = ''; }; mic.classList.add('on'); hear.textContent = 'Listening'; rec.start(); };
})();

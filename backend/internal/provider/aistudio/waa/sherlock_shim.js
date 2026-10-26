
  // capture all errors with stacks
  try {
    globalThis.addEventListener('error', e => {
      try { globalThis.__fortLog('VMERR: ' + (e.error && e.error.stack || e.message || e)); } catch (_) {}
    });
    globalThis.addEventListener('unhandledrejection', e => {
      try { globalThis.__fortLog('VMREJ: ' + (e.reason && e.reason.stack || e.reason)); } catch (_) {}
    });
    window.onerror = (m, u, l, c, err) => {
      try { globalThis.__fortLog('VMERR2: ' + (err && err.stack || m)); } catch (_) {}
    };
  } catch (e) {}
(function () {
  // repair document tree if it never got populated (init may have hit TDZ on insert)
  try {
    if (document && document.childNodes && document.childNodes.length === 0) {
      const root = document.documentElement;
      const head = document.head;
      const body = document.body;
      if (root) { try { document.appendChild(root); } catch (_) {} }
      if (root && head) { try { root.appendChild(head); } catch (_) {} }
      if (root && body) { try { root.appendChild(body); } catch (_) {} }
      globalThis.__fortLog('tree repaired: docKids=' + document.childNodes.length);
    }
  } catch (e) {}
  function safeB64(x) {
    try {
      if (x == null) return null;
      if (typeof x === 'string') return btoa(unescape(encodeURIComponent(x)));
      if (x instanceof ArrayBuffer) { let s=''; new Uint8Array(x).forEach(b=>s+=String.fromCharCode(b)); return btoa(s); }
      if (ArrayBuffer.isView(x)) { let s=''; new Uint8Array(x.buffer, x.byteOffset, x.byteLength).forEach(b=>s+=String.fromCharCode(b)); return btoa(s); }
      return btoa(String(x));
    } catch (e) { try { return btoa(String(x)); } catch (_) { return null; } }
  }
  const netRequest = globalThis.__netRequest;
  const log = globalThis.__fortLog;

  // sessionStorage
  const ss = new Map();
  globalThis.sessionStorage = {
    getItem: k => ss.has(String(k)) ? ss.get(String(k)) : null,
    setItem: (k, v) => ss.set(String(k), String(v)),
    removeItem: k => ss.delete(String(k)),
    clear: () => ss.clear(),
    key: i => [...ss.keys()][i] ?? null,
    get length() { return ss.size; },
  };

  // document state
  try { Object.defineProperty(document, 'readyState', { get: () => 'complete', configurable: true }); } catch(e) {}
  try { Object.defineProperty(document, 'visibilityState', { get: () => 'visible', configurable: true }); } catch(e) {}
  try { Object.defineProperty(document, 'hidden', { get: () => false, configurable: true }); } catch(e) {}
  try { document.hasFocus = () => true; } catch(e) {}

  // performance.timing — forter wpt reads this
  const t0 = Date.now();
  try {
    performance.timing = {
      navigationStart: t0 - 900, fetchStart: t0 - 880, domainLookupStart: t0 - 860,
      domainLookupEnd: t0 - 820, connectStart: t0 - 810, secureConnectionStart: t0 - 800,
      connectEnd: t0 - 700, requestStart: t0 - 690, responseStart: t0 - 500,
      responseEnd: t0 - 480, domLoading: t0 - 470, domInteractive: t0 - 200,
      domContentLoadedEventStart: t0 - 190, domContentLoadedEventEnd: t0 - 185,
      domComplete: t0 - 50, loadEventStart: t0 - 40, loadEventEnd: t0 - 30,
    };
  } catch (e) {}

  // atob/btoa — used all over arkose/forter/sherlock; Node's vm context
  // does NOT provide them, and missing atob makes Mn() hang silently.
  // Pure-JS (no Buffer — Buffer is a host global, absent inside the vm).
  if (typeof globalThis.btoa !== 'function' || typeof globalThis.atob !== 'function') {
    const B64C = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
    globalThis.btoa = function (input) {
      const str = String(input);
      let out = '';
      for (let i = 0; i < str.length; i += 3) {
        const a = str.charCodeAt(i) & 0xff;
        const b = i + 1 < str.length ? str.charCodeAt(i + 1) & 0xff : NaN;
        const c = i + 2 < str.length ? str.charCodeAt(i + 2) & 0xff : NaN;
        out += B64C[a >> 2]
          + B64C[((a & 3) << 4) | (isNaN(b) ? 0 : b >> 4)]
          + (isNaN(b) ? '=' : B64C[((b & 15) << 2) | (isNaN(c) ? 0 : c >> 6)])
          + (isNaN(c) ? '=' : B64C[c & 63]);
      }
      return out;
    };
    const B64R = {}; for (let i = 0; i < 64; i++) B64R[B64C[i]] = i;
    globalThis.atob = function (input) {
      const str = String(input).replace(/[^A-Za-z0-9+/=]/g, '');
      let out = '';
      for (let i = 0; i < str.length; i += 4) {
        const n = (B64R[str[i]] << 18) | (B64R[str[i + 1]] << 12) | ((B64R[str[i + 2]] || 0) << 6) | (B64R[str[i + 3]] || 0);
        out += String.fromCharCode((n >> 16) & 0xff)
          + (str[i + 2] === '=' ? '' : String.fromCharCode((n >> 8) & 0xff))
          + (str[i + 3] === '=' ? '' : String.fromCharCode(n & 0xff));
      }
      return out;
    };
  }
  try { window.btoa = globalThis.btoa; window.atob = globalThis.atob; } catch (_) {}
  try { if (typeof self === 'object' && self) { self.btoa = globalThis.btoa; self.atob = globalThis.atob; } } catch (_) {}

  // fetch shim
  globalThis.fetch = function (url, opts) {
    opts = opts || {};
    try { globalThis.__fortLog && globalThis.__fortLog('FC-REQ ' + (opts.method || 'GET') + ' ' + String(url).slice(0, 140)); } catch (_) {}
    return new Promise((resolve, reject) => {
      let bodyB64 = null;
      if (opts.body != null) {
        bodyB64 = typeof opts.body === 'string'
          ? safeB64(opts.body)
          : btoa(String(opts.body));
      }
      const headers = {};
      for (const [k, v] of Object.entries(opts.headers || {})) headers[k] = v;
      netRequest(JSON.stringify({ method: opts.method || 'GET', url: String(url), headers, bodyB64 }), (respJSON) => {
        try {
        const r = JSON.parse(respJSON);
        if (r.error) return reject(new TypeError('NetworkError: ' + r.error));
        const text = r.bodyText || '';
        const hdrs = r.headers || {};
        resolve({
          ok: r.status >= 200 && r.status < 300,
          status: r.status, statusText: '',
          url: String(url), redirected: false, type: 'cors',
          headers: { get: (k) => hdrs[String(k).toLowerCase()] ?? null, has: (k) => hdrs[String(k).toLowerCase()] != null, forEach: (f) => Object.entries(hdrs).forEach(([k, v]) => f(v, k)) },
          text: () => Promise.resolve(text),
          json: () => Promise.resolve(JSON.parse(text)),
          arrayBuffer: () => { const bs = atob(r.bodyB64 || ''); const b = new Uint8Array(bs.length); for (let i = 0; i < bs.length; i++) b[i] = bs.charCodeAt(i); return Promise.resolve(b.buffer); },
          clone() { return this; },
        });
        } catch (e) { globalThis.__fortLog('FETCH-CB-ERR ' + String(e.stack || e).slice(0, 400) + ' url=' + url); }
      });
    });
  };

  // XMLHttpRequest — forter uses it for challenge + prop.json
  class XHR {
    constructor() {
      this._method = 'GET'; this._url = ''; this._headers = {};
      this.readyState = 0; this.status = 0; this.statusText = '';
      this.response = null; this.responseText = ''; this.responseURL = '';
      this.responseType = ''; this.timeout = 0; this.withCredentials = false;
      this._respHeaders = {};
      this.upload = { addEventListener(){}, removeEventListener(){}, dispatchEvent(){return true} };
    }
    open(m, u, a) { this._method = String(m); this._url = String(u); this.readyState = 1; this._fire('readystatechange'); }
    setRequestHeader(k, v) { this._headers[String(k).toLowerCase()] = v; }
    getResponseHeader(k) { return this._respHeaders[String(k).toLowerCase()] ?? null; }
    getAllResponseHeaders() { return Object.entries(this._respHeaders).map(([k, v]) => k + ': ' + v).join('\\r\\n') + '\\r\\n'; }
    overrideMimeType() {}
    abort() {}
    send(body) {
      const self = this;
      try { globalThis.__fortLog && globalThis.__fortLog('XHR-REQ ' + self._method + ' ' + String(self._url).slice(0, 140)); } catch (_) {}
      let bodyB64 = null;
      if (body != null) {
        if (typeof body === 'string') bodyB64 = safeB64(body);
        else if (body instanceof ArrayBuffer) { let s=''; new Uint8Array(body).forEach(b=>s+=String.fromCharCode(b)); bodyB64 = btoa(s); }
        else if (ArrayBuffer.isView(body)) { let s=''; new Uint8Array(body.buffer, body.byteOffset, body.byteLength).forEach(b=>s+=String.fromCharCode(b)); bodyB64 = btoa(s); }
        else bodyB64 = btoa(String(body));
      }
      netRequest(JSON.stringify({ method: self._method, url: self._url, headers: self._headers, bodyB64 }), (respJSON) => {
        try {
        const r = JSON.parse(respJSON);
        if (r.error) { self._fire('error'); self._fire('loadend'); return; }
        self.status = r.status; self._respHeaders = r.headers || {};
        const bs = atob(r.bodyB64 || '');
        const bytes = new Uint8Array(bs.length);
        for (let i = 0; i < bs.length; i++) bytes[i] = bs.charCodeAt(i);
        const text = new TextDecoder('utf-8').decode(bytes);
        self.responseText = text;
        if (self.responseType === 'arraybuffer') self.response = bytes.buffer;
        else if (self.responseType === 'json') { try { self.response = JSON.parse(text); } catch (e) { self.response = null; } }
        else self.response = self.responseText;
        self.readyState = 4;
        self._fire('readystatechange');
        if (self.status >= 200 && self.status < 400) self._fire('load');
        else self._fire('error');
        self._fire('loadend');
        } catch (e) { globalThis.__fortLog('XHR-CB-ERR ' + String(e.stack || e).slice(0, 400) + ' url=' + self._url); }
      });
    }
    _fire(type) {
      const ev = { type, target: this, currentTarget: this };
      try { if (typeof this['on' + type] === 'function') this['on' + type](ev); } catch (e) {
        globalThis.__fortLog('XHR-EVT-ERR ' + type + ' ' + String(e.stack || e).slice(0, 400) + ' url=' + this._url);
      }
    }
    addEventListener(t, f) { this['on' + t] = f; }
    removeEventListener() {}
    dispatchEvent() { return true; }
  }
  globalThis.XMLHttpRequest = XHR;

  // sendBeacon
  try {
    navigator.sendBeacon = function (u, d) {
      try { globalThis.__fortLog && globalThis.__fortLog('BEACON ' + String(u).slice(0, 120)); } catch (_) {}
      let b = null;
      try { b = safeB64(d); } catch (e) {}
      netRequest(JSON.stringify({ method: 'POST', url: String(u), headers: { 'Content-Type': 'text/plain' }, bodyB64: b }), () => {});
      return true;
    };
  } catch (e) {}

  // dynamic <script src> loading
  const scriptQueue = [];
  globalThis.__fireScriptLoad = function (ref) {
    const el = scriptQueue.find(s => s.__ref === ref);
    if (!el) return;
    try { if (typeof el.onload === 'function') el.onload({ type: 'load' }); } catch (e) { log('onload err', e.message); }
    try { el.dispatchEvent && el.dispatchEvent(new Event('load')); } catch (e) {}
  };
  function watchScript(el) {
    if (!el || el.__watched) return;
    el.__watched = true;
    el.__ref = 's' + Math.random().toString(16).slice(2);
    scriptQueue.push(el);
    // when src is set and it's inserted, fetch it
    let _src = '';
    try {
      Object.defineProperty(el, 'src', {
        get() { return _src; },
        set(v) {
          _src = String(v);
          try { if (el.setAttribute) el.setAttribute('src', _src); } catch (_) {}
          // defer a tick so onload can be assigned first
          setTimeout(() => globalThis.__loadScript(_src, el.__ref), 0);
        },
        configurable: true,
      });
    } catch (e) { log('src wrap err ' + e.message); }
    // inline script content — sherlock injects forter bootstrap via innerHTML
    for (const prop of ['innerHTML', 'textContent', 'innerText', 'text']) {
      try {
        let _v = '';
        const protoDesc = Object.getOwnPropertyDescriptor(el, prop);
        Object.defineProperty(el, prop, {
          get() { return _v; },
          set(v) {
            _v = String(v);
            if (_v && _v.length > 20) {
              setTimeout(() => {
                try { (0, eval)(_v); log('inline script ran ' + _v.length + 'B'); }
                catch (e) { log('inline script err: ' + e.message); }
              }, 0);
            }
          },
          configurable: true,
        });
      } catch (e) {}
    }
  }
  // iframe script injection — arkose api.js puts its collector inside an
  // iframe via srcdoc / contentDocument.write / data: src. Execute any
  // script found inside via the frame realm's own eval.
  function runFrameScripts(fel, html) {
    setTimeout(() => {
      try {
        const fw = fel.contentWindow;
        if (!fw) return;
        const scripts = [];
        String(html).replace(/<script\b[^>]*src=["']([^"']+)["'][^>]*>/gi, (m, s) => {
          scripts.push({ src: s }); return m;
        });
        String(html).replace(/<script\b(?![^>]*src=)[^>]*>([\s\S]*?)<\/script>/gi, (m, code) => {
          scripts.push({ code }); return m;
        });
        for (const s of scripts) {
          if (s.code && s.code.trim()) {
            globalThis.__fortLog('frame srcdoc script ' + s.code.length + 'B');
            try { fw.eval(s.code); } catch (e) { globalThis.__fortLog('frame eval err: ' + String(e.stack || e).slice(0, 300)); }
          } else if (s.src) {
            globalThis.__fortLog('frame srcdoc ext script ' + s.src);
            netRequest(JSON.stringify({ method: 'GET', url: String(s.src) }), (r) => {
              try {
                const txt = JSON.parse(r).bodyText || '';
                globalThis.__fortLog('frame ext loaded ' + txt.length + 'B');
                fw.eval(txt);
              } catch (e) { globalThis.__fortLog('frame ext err: ' + String(e.stack || e).slice(0, 300)); }
            });
          }
        }
      } catch (e) { globalThis.__fortLog('runFrameScripts err: ' + e.message); }
    }, 0);
  }
  function watchIframe(el) {
    if (!el || el.__iwatched) return;
    el.__iwatched = true;
    try {
      let _sd = '';
      Object.defineProperty(el, 'srcdoc', {
        get() { return _sd; },
        set(v) { _sd = String(v); globalThis.__fortLog('iframe srcdoc set ' + _sd.length + 'B'); runFrameScripts(el, _sd); },
        configurable: true,
      });
    } catch (e) {}
    try {
      let _fsrc = '';
      Object.defineProperty(el, 'src', {
        get() { return _fsrc; },
        set(v) {
          _fsrc = String(v);
          try { el.setAttribute && el.setAttribute('src', _fsrc); } catch (_) {}
          if (/^https?:/i.test(_fsrc)) {
            globalThis.__fortLog('iframe src set ' + _fsrc.slice(0, 100));
            const t = setInterval(() => {
              const fw = el.contentWindow;
              if (fw && fw.__loadFrameDoc) {
                clearInterval(t);
                try { fw.__loadFrameDoc(_fsrc); } catch (e) { log('frameDoc err ' + e.message); }
              }
            }, 50);
            setTimeout(() => clearInterval(t), 60000);
          }
        },
        configurable: true,
      });
    } catch (e) {}
    try {
      const _sa = el.setAttribute ? el.setAttribute.bind(el) : null;
      el.setAttribute = function (k, v) {
        const kk = String(k).toLowerCase();
        if (kk === 'srcdoc') { globalThis.__fortLog('iframe srcdoc attr ' + String(v).length + 'B'); runFrameScripts(el, v); }
        if (kk === 'src' && /^https?:/i.test(String(v))) {
          globalThis.__fortLog('iframe src attr ' + String(v).slice(0, 100));
          const u = String(v);
          const t = setInterval(() => {
            const fw = el.contentWindow;
            if (fw && fw.__loadFrameDoc) { clearInterval(t); try { fw.__loadFrameDoc(u); } catch (e) {} }
          }, 50);
          setTimeout(() => clearInterval(t), 60000);
        }
        if (_sa) return _sa(k, v);
      };
    } catch (e) {}
    // contentDocument.write / open
    setTimeout(() => {
      try {
        const cd = el.contentDocument;
        if (!cd) return;
        const _w = cd.write ? cd.write.bind(cd) : null;
        cd.write = function (h) { globalThis.__fortLog('iframe doc.write ' + String(h).length + 'B'); runFrameScripts(el, h); if (_w) try { _w(h); } catch (_) {} };
        if (cd.open) cd.open = function () { return cd; };
      } catch (e) {}
    }, 0);
  }
  const _ce = document.createElement.bind(document);
  document.createElement = function (tag) {
    const el = _ce(tag);
    const t = String(tag).toLowerCase();
    if (t === 'script') watchScript(el);
    if (t === 'iframe') watchIframe(el);
    return el;
  };

  // MutationObserver noop (sherlock installs one on body)
  globalThis.MutationObserver = class {
    constructor(cb) { this._cb = cb; }
    observe() {}
    disconnect() {}
    takeRecords() { return []; }
  };

  // Blob + createObjectURL + Worker — forter PoW runs in a Worker
  globalThis.__blobStore = new Map();
  try {
    globalThis.Blob = class {
      constructor(parts, opts) {
        this.__parts = (parts || []).map(p => typeof p === 'string' ? p : (p && p.__text ? p.__text : String(p)));
        this.type = opts && opts.type || '';
      }
    };
    URL.createObjectURL = (b) => {
      const u = 'blob:' + location.origin + '/' + Math.random().toString(16).slice(2);
      globalThis.__blobStore.set(u, (b && b.__parts || []).join(''));
      return u;
    };
    URL.revokeObjectURL = (u) => { globalThis.__blobStore.delete(u); };
  } catch (e) {}
  try { Object.defineProperty(Notification, 'permission', { get: () => 'default' }); } catch (e) {
    try { Notification.permission = 'default'; } catch (_) {}
  }
  try {
    globalThis.Worker = class VMWorker {
      constructor(src) {
        const listeners = { message: [], error: [] };
        const self = this;
        this._l = listeners;
        const start = (code) => {
          globalThis.__fortLog('new Worker src=' + String(src).slice(0, 80) + ' srclen=' + code.length);
          this._wctx = globalThis.__spawnWorker(code, {
            postMessage(msg) {
              setTimeout(() => {
                const ev = { type: 'message', data: msg, target: self };
                try { if (self.onmessage) self.onmessage(ev); } catch (e) {}
                for (const f of listeners.message) try { f(ev); } catch (e) {}
              }, 0);
            },
          }, (err) => {
            setTimeout(() => { try { if (self.onerror) self.onerror({ type: 'error', message: String(err) }); } catch (e) {} }, 0);
          });
        };
        const cached = globalThis.__blobStore.get(String(src)) || '';
        if (!cached && /^https?:/i.test(String(src))) {
          globalThis.__fortLog('worker fetch ' + String(src).slice(0, 80));
          netRequest(JSON.stringify({ method: 'GET', url: String(src) }), (r) => {
            try { start(JSON.parse(r).bodyText || ''); } catch (e) { globalThis.__fortLog('worker fetch err ' + e.message); }
          });
        } else start(cached);
      }
      postMessage(msg) {
        const wctx = this._wctx;
        setTimeout(() => {
          try {
            const h = wctx && (wctx.onmessage || (wctx.self && wctx.self.onmessage));
            if (h) h({ data: msg });
          } catch (e) {}
        }, 0);
      }
      terminate() {}
      addEventListener(t, f) { (this._l[t] = this._l[t] || []).push(f); }
      removeEventListener() {}
      dispatchEvent() { return true; }
    };
  } catch (e) {}

  // trace timer callbacks — last logged entry before a CPU-spin identifies the culprit
  try {
    const _st = globalThis.setTimeout;
    const _si = globalThis.setInterval;
    const snip = (fn) => (typeof fn === 'function' ? fn.toString() : String(fn)).replace(/\s+/g, ' ').slice(0, 100);
    globalThis.setTimeout = function (fn, ms, ...args) {
      const wrap = function () {
        if (globalThis.__traceTimers) { try { globalThis.__fortLog('timer cb> ' + snip(fn)); } catch (_) {} }
        return typeof fn === 'function' ? fn(...args) : undefined;
      };
      return _st(wrap, ms);
    };
    globalThis.setInterval = function (fn, ms, ...args) {
      const wrap = function () {
        if (globalThis.__traceTimers) { try { globalThis.__fortLog('interval cb> ' + snip(fn)); } catch (_) {} }
        return typeof fn === 'function' ? fn(...args) : undefined;
      };
      return _si(wrap, ms);
    };
  } catch (e) {}

  // REAL MutationObserver — arkose's promise scheduler flips a text node's data
  // to flush its async queue; a noop observer deadlocks the entire engine.
  try {
    globalThis.MutationObserver = class {
      constructor(cb) { this.__cb = cb; this.__targets = []; this.__seen = new Map(); this.__iv = setInterval(() => this.__scan(), 2); }
      observe(t, opts) {
        opts = opts || {};
        this.__targets.push({ t, opts });
        try { this.__seen.set(t, String(t && (t.data !== undefined ? t.data : t.textContent) || '')); } catch (_) {}
      }
      __scan() {
        for (const it of this.__targets) {
          try {
            if (!it.opts.characterData && !it.opts.attributes && !it.opts.childList && !it.opts.subtree) continue;
            const cur = String(it.t && (it.t.data !== undefined ? it.t.data : it.t.textContent) || '');
            if (this.__seen.get(it.t) !== cur) {
              this.__seen.set(it.t, cur);
              if (!globalThis.__moFires) { globalThis.__moFires = 0; globalThis.__fortLog('mutationObserver first fire'); }
              globalThis.__moFires++;
              globalThis.__moInCb = Date.now();
              try { this.__cb([{ type: 'characterData', target: it.t }], this); } finally { globalThis.__moInCb = 0; }
            }
          } catch (e) {}
        }
      }
      disconnect() { clearInterval(this.__iv); this.__targets = []; }
      takeRecords() { return []; }
    };
  } catch (e) {}

  // ── arkose collector needs: webrtc / audio / fonts / mediaDevices / idb ──
  try {
    if (!globalThis.RTCPeerConnection) {
      class VMRTCPC {
        constructor(cfg) { this.iceServers = (cfg && cfg.iceServers) || []; this.localDescription = null; this.remoteDescription = null; this.iceConnectionState = 'new'; this.connectionState = 'new'; this.iceGatheringState = 'new'; this.signalingState = 'stable'; this.onicecandidate = null; this.ondatachannel = null; this.onicegatheringstatechange = null; this.oniceconnectionstatechange = null; this.onnegotiationneeded = null; this._chs = []; }
        createDataChannel(label, opts) { const ch = { label: String(label || ''), readyState: 'open', send() {}, close() {}, addEventListener() {}, removeEventListener() {} }; this._chs.push(ch); return ch; }
        createOffer() { return Promise.resolve({ type: 'offer', sdp: 'v=0\\r\\no=- 4611731400430051336 2 IN IP4 127.0.0.1\\r\\ns=-\\r\\nt=0 0\\r\\na=group:BUNDLE data\\r\\na=msid-semantic: WMS\\r\\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\\r\\nc=IN IP4 0.0.0.0\\r\\na=ice-ufrag:abcd\\r\\na=ice-pwd:abcdefghijklmnopqrstuvwxyz12\\r\\na=ice-options:trickle\\r\\na=fingerprint:sha-256 00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00\\r\\na=setup:actpass\\r\\na=mid:data\\r\\na=sctp-port:5000\\r\\n' }); }
        createAnswer() { return Promise.resolve({ type: 'answer', sdp: 'v=0\\r\\no=- 0 0 IN IP4 127.0.0.1\\r\\ns=-\\r\\nt=0 0\\r\\n' }); }
        setLocalDescription(d) { this.localDescription = d || this.localDescription; this.iceGatheringState = 'gathering'; const self = this; setTimeout(() => { self.iceGatheringState = 'complete'; try { if (self.onicegatheringstatechange) self.onicegatheringstatechange({ target: self }); } catch (e) {} try { if (self.onicecandidate) self.onicecandidate({ target: self, candidate: null }); } catch (e) {} }, 0); return Promise.resolve(); }
        setRemoteDescription() { return Promise.resolve(); }
        addIceCandidate() { return Promise.resolve(); }
        getStats() { return Promise.resolve(new Map()); }
        getSenders() { return []; }
        getReceivers() { return []; }
        getTransceivers() { return []; }
        close() { this.connectionState = 'closed'; }
        addEventListener(t, f) { this['on' + t] = f; }
        removeEventListener() {}
        dispatchEvent() { return true; }
      }
      globalThis.RTCPeerConnection = VMRTCPC;
      globalThis.webkitRTCPeerConnection = VMRTCPC;
    }
  } catch (e) {}
  try {
    if (!globalThis.AudioContext) {
      const mkNode = () => ({ connect() { return mkNode(); }, disconnect() {}, start() {}, stop() {}, copyToChannel() {}, getChannelData() { return new Float32Array(0); }, createGain() { return { gain: { value: 0, setValueAtTime() {}, linearRampToValueAtTime() {}, exponentialRampToValueAtTime() {} }, connect() { return mkNode(); }, disconnect() {} }; } });
      class VMAudioCtx {
        constructor() { this.sampleRate = 44100; this.state = 'running'; this.currentTime = 0; this.destination = { channelCount: 2, channelCountMode: 'max', maxChannelCount: 2 }; this.baseLatency = 0.005; this.outputLatency = 0.01; }
        createAnalyser() { return { fftSize: 2048, frequencyBinCount: 1024, getByteFrequencyData() {}, getByteTimeDomainData() {}, getFloatFrequencyData() {}, connect() {}, disconnect() {} }; }
        createBiquadFilter() { return { type: 'lowpass', frequency: { value: 350 }, Q: { value: 1 }, gain: { value: 0 }, connect() { return mkNode(); }, disconnect() {} }; }
        createBuffer(ch, len, rate) { const data = new Array(ch).fill(null).map(() => new Float32Array(len)); return { numberOfChannels: ch, length: len, sampleRate: rate, duration: len / rate, getChannelData: (i) => data[i], copyToChannel() {}, copyFromChannel() {} }; }
        createBufferSource() { return { buffer: null, loop: false, connect() { return mkNode(); }, disconnect() {}, start() {}, stop() {}, onended: null }; }
        createChannelMerger() { return { connect() { return mkNode(); }, disconnect() {} }; }
        createChannelSplitter() { return { connect() { return mkNode(); }, disconnect() {} }; }
        createDynamicsCompressor() { return { threshold: { value: -50 }, knee: { value: 40 }, ratio: { value: 12 }, attack: { value: 0 }, release: { value: 0.25 }, connect() { return mkNode(); }, disconnect() {} }; }
        createGain() { return { gain: { value: 0, setValueAtTime() {}, linearRampToValueAtTime() {}, exponentialRampToValueAtTime() {} }, connect() { return mkNode(); }, disconnect() {} }; }
        createOscillator() { return { type: 'triangle', frequency: { value: 10000, setValueAtTime() {}, linearRampToValueAtTime() {} }, connect() { return mkNode(); }, disconnect() {}, start() {}, stop() {} }; }
        createScriptProcessor() { return { connect() { return mkNode(); }, disconnect() {}, onaudioprocess: null }; }
        suspend() { return Promise.resolve(); }
        resume() { return Promise.resolve(); }
        close() { this.state = 'closed'; return Promise.resolve(); }
        addEventListener() {}
        removeEventListener() {}
      }
      class VMOfflineCtx extends VMAudioCtx {
        constructor(ch, len, rate) { super(); this._ch = ch; this._len = len; this.sampleRate = rate || 44100; }
        startRendering() {
          const self = this;
          return Promise.resolve({ numberOfChannels: self._ch, length: self._len, sampleRate: self.sampleRate, duration: self._len / self.sampleRate, getChannelData() { return new Float32Array(self._len); } });
        }
      }
      globalThis.AudioContext = VMAudioCtx;
      globalThis.webkitAudioContext = VMAudioCtx;
      globalThis.OfflineAudioContext = VMOfflineCtx;
      globalThis.webkitOfflineAudioContext = VMOfflineCtx;
    }
  } catch (e) {}
  try {
    if (!document.fonts) document.fonts = { size: 0, status: 'loaded', ready: Promise.resolve(), check: (f) => !/nonexistent/i.test(String(f)), load: () => Promise.resolve([]), forEach() {}, entries() { return [][Symbol.iterator](); }, values() { return [][Symbol.iterator](); }, keys() { return [][Symbol.iterator](); }, [Symbol.iterator]: function* () {}, add() {}, delete() {}, clear() {} };
    if (!navigator.mediaDevices) navigator.mediaDevices = { enumerateDevices: () => Promise.resolve([]), getSupportedConstraints: () => ({}), getUserMedia: () => Promise.reject(new DOMException ? new DOMException('denied', 'NotAllowedError') : new Error('denied')), getDisplayMedia: () => Promise.reject(new Error('denied')), addEventListener() {}, removeEventListener() {} };
    if (!navigator.permissions) navigator.permissions = { query: (d) => Promise.resolve({ state: 'prompt', name: d && d.name, onchange: null, addEventListener() {}, removeEventListener() {} }) };
  } catch (e) {}
  try {
    if (!globalThis.indexedDB) {
      // a request that resolves asynchronously — arkose's persistence layer
      // awaits `req.onsuccess`, so every store op must actually fire it
      const req = (v) => {
        const r = { result: v === undefined ? null : v, error: null, readyState: 'pending', source: null, transaction: null, onsuccess: null, onerror: null, onupgradeneeded: null, onblocked: null, addEventListener() {}, removeEventListener() {} };
        setTimeout(() => { r.readyState = 'done'; try { r.onsuccess && r.onsuccess({ target: r }); } catch (e) {} }, 0);
        return r;
      };
      const __idbLog = (m) => { try { globalThis.__fortLog && globalThis.__fortLog('idb ' + m); } catch (_) {} };
      const store = () => ({
        get(k) { __idbLog('get ' + String(k).slice(0, 40)); return req(null); },
        put(v, k) { return req(k === undefined ? v : k); },
        add(v, k) { return req(k === undefined ? v : k); },
        delete(k) { return req(undefined); },
        clear() { return req(undefined); },
        getAll() { return req([]); },
        getAllKeys() { return req([]); },
        getKey() { return req(null); },
        count() { return req(0); },
        openCursor() { return req(null); },
        openKeyCursor() { return req(null); },
        index(n) { return { name: n, get() { return req(null); }, getAll() { return req([]); }, count() { return req(0); }, openCursor() { return req(null); } }; },
        createIndex() {},
        deleteIndex() {},
        indexNames: { length: 0, contains: () => false, item: () => null, [Symbol.iterator]: function* () {} },
        keyPath: null, name: 'store', autoIncrement: false,
      });
      const tx = () => ({
        objectStore: () => store(),
        objectStoreNames: { length: 0, contains: () => false },
        abort() {}, commit() {}, addEventListener() {}, removeEventListener() {},
        oncomplete: null, onerror: null, onabort: null,
        durability: 'default', mode: 'readonly',
      });
      globalThis.indexedDB = {
        open(name, ver) {
          __idbLog('open ' + name + ' v' + ver);
          const r = { result: null, error: null, readyState: 'pending', source: null, transaction: null, onsuccess: null, onerror: null, onupgradeneeded: null, onblocked: null, addEventListener() {}, removeEventListener() {} };
          const db = {
            name: String(name), version: ver || 1,
            objectStoreNames: { length: 0, contains: () => false, item: () => null, [Symbol.iterator]: function* () {} },
            close() {},
            createObjectStore() { return Object.assign(store(), { createIndex() {}, deleteIndex() {} }); },
            deleteObjectStore() {},
            transaction: (names, mode) => { const t = tx(); t.mode = mode || 'readonly'; setTimeout(() => { try { t.oncomplete && t.oncomplete({ target: t }); } catch (e) {} }, 1); return t; },
            addEventListener() {}, removeEventListener() {},
          };
          r.result = db;
          setTimeout(() => {
            try { r.onupgradeneeded && r.onupgradeneeded({ target: r, oldVersion: 0, newVersion: ver || 1 }); } catch (e) { __idbLog('upgradeneeded err ' + e.message); }
            try { r.onsuccess && r.onsuccess({ target: r }); __idbLog('opened ' + name); } catch (e) { __idbLog('onsuccess err ' + e.message); }
          }, 0);
          return r;
        },
        deleteDatabase() { const r = { result: null, error: null, readyState: 'pending', onsuccess: null, onerror: null, onblocked: null, addEventListener() {}, removeEventListener() {} }; setTimeout(() => { r.readyState = 'done'; try { r.onsuccess && r.onsuccess({ target: r }); } catch (e) {} }, 0); return r; },
        cmp: () => 0,
      };
    }
    if (!globalThis.openDatabase) globalThis.openDatabase = function () { return { transaction(cb) { try { cb && cb({ executeSql(sql, args, ok) { try { ok && ok(null, { rows: { length: 0, item: () => null } }); } catch (e) {} } }); } catch (e) {} }, readTransaction(cb) { this.transaction(cb); } }; };
    if (!globalThis.DOMException) globalThis.DOMException = class DOMException extends Error { constructor(msg, name) { super(msg); this.name = name || 'Error'; } };
  } catch (e) {}

  // arkose inline mode resolves its detection element — make it exist
  try {
    if (!document.querySelector('#arkose-detection-button') && document.body) {
      const btn = document.createElement('div');
      btn.id = 'arkose-detection-button';
      btn.setAttribute && btn.setAttribute('id', 'arkose-detection-button');
      document.body.appendChild(btn);
      globalThis.__fortLog('injected #arkose-detection-button');
    }
  } catch (e) {}

  globalThis.__capturedToken = null;
  document.addEventListener('ftr:tokenReady', function (e) {
    globalThis.__capturedToken = e.detail || e;
    log('tokenReady detail len=' + String(globalThis.__capturedToken).length);
  });
})();

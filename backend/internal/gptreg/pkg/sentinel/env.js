// env.js —— goja 沙箱内的浏览器环境（对标上游 Node vm 沙箱的必要面）。
//
// 宿主(Go)预先提供:
//   __goRandomBytes(len) -> number[]
//   __goNowMs() -> number
//   __goRandomUUID() -> string
//   __goDigest(algo, Uint8Array|ArrayBuffer) -> Promise<Uint8Array>
//   __goBytesToB64(bytes) / __goB64ToBytes(str)
// 且 eventloop 已提供 setTimeout/clearTimeout/setInterval/clearInterval。
//
// 输入(Go 侧写入全局字符串): __input = JSON {device_id, user_agent, screen_width,
//   screen_height, language, languages, platform, vendor, hardware_concurrency,
//   max_touch_points, device_pixel_ratio, timezone, device_memory?, ...}
// 本脚本把 document.cookie / navigator / screen / Intl 时区等与 __input 对齐。

(function () {
  'use strict';
  var input = {};
  try { input = JSON.parse(typeof __input === 'string' ? __input : '{}') || {}; } catch (e) {}

  var screenW = Number(input.screen_width || 1920);
  var screenH = Number(input.screen_height || 1080);
  var ua = String(input.user_agent || 'Mozilla/5.0');
  var langPrimary = String(input.language || 'en-US');
  var langList = Array.isArray(input.languages) && input.languages.length ? input.languages : [langPrimary, 'en'];
  var navPlatform = input.platform != null ? String(input.platform) : 'Win32';
  var navVendor = input.vendor != null ? String(input.vendor) : 'Google Inc.';
  var targetTz = String(input.timezone || 'UTC');
  var did = String(input.device_id || '');

  // ---------- storage ----------
  function mkStorage() {
    var m = new Map();
    return {
      get length() { return m.size; },
      clear: function () { m.clear(); },
      getItem: function (k) { return m.has(String(k)) ? m.get(String(k)) : null; },
      setItem: function (k, v) { m.set(String(k), String(v)); },
      removeItem: function (k) { m.delete(String(k)); },
      key: function (i) { var ks = Array.from(m.keys()); return i < ks.length ? ks[i] : null; },
    };
  }
  var localStorage = mkStorage();
  var sessionStorage = mkStorage();

  // ---------- 事件基础设施（window/document/元素共用一份监听表） ----------
  var __listeners = new Map();

  function addListener(type, cb) {
    if (typeof cb !== 'function') return;
    var arr = __listeners.get(String(type)) || [];
    arr.push(cb);
    __listeners.set(String(type), arr);
  }
  function removeListener(type, cb) {
    var arr = __listeners.get(String(type)) || [];
    __listeners.set(String(type), arr.filter(function (f) { return f !== cb; }));
  }
  function mkEvent(type, init) {
    var ev = {
      type: String(type), bubbles: true, cancelable: true, defaultPrevented: false,
      timeStamp: typeof performance !== 'undefined' && performance.now ? performance.now() : 0,
      target: null, currentTarget: null,
      preventDefault: function () { this.defaultPrevented = true; },
      stopPropagation: function () {}, stopImmediatePropagation: function () {},
    };
    if (init) for (var k in init) { if (k !== 'type') ev[k] = init[k]; }
    return ev;
  }
  function dispatchEvent(type, init) {
    var ev = mkEvent(type, init || {});
    var arr = (__listeners.get(String(type)) || []).slice();
    for (var i = 0; i < arr.length; i++) { try { arr[i](ev); } catch (e) {} }
    return true;
  }

  // ---------- 元素 mock ----------
  var iframeObject = null;

  function genericElement(tagName) {
    var tag = String(tagName || 'div').toLowerCase();
    return {
      nodeType: 1, tagName: tag.toUpperCase(), nodeName: tag.toUpperCase(),
      style: {}, children: [], childNodes: [], src: '', id: '', className: '', innerHTML: '',
      textContent: '', parentNode: null,
      appendChild: function (child) { this.children.push(child); child.parentNode = this; return child; },
      removeChild: function (child) { this.children = this.children.filter(function (x) { return x !== child; }); return child; },
      insertBefore: function (n) { this.children.push(n); return n; },
      setAttribute: function () {}, getAttribute: function () { return null; },
      hasAttribute: function () { return false; }, removeAttribute: function () {},
      addEventListener: function () {}, removeEventListener: function () {},
      dispatchEvent: function () { return true; },
      cloneNode: function () { return genericElement(tagName); },
      contains: function () { return false; },
      getBoundingClientRect: function () {
        return { x: 0, y: 0, width: 0, height: 0, top: 0, left: 0, right: 0, bottom: 0 };
      },
      focus: function () {}, blur: function () {}, click: function () {},
    };
  }

  function canvas2dCtx(canvas) {
    return {
      canvas: canvas, fillStyle: '', strokeStyle: '', lineWidth: 1, font: '10px sans-serif',
      textAlign: 'start', textBaseline: 'alphabetic', globalAlpha: 1, globalCompositeOperation: 'source-over',
      fillRect: function () {}, clearRect: function () {}, strokeRect: function () {},
      getImageData: function () { return { data: new Uint8Array(0) }; },
      putImageData: function () {}, createImageData: function () { return { data: new Uint8Array(0) }; },
      setTransform: function () {}, resetTransform: function () {}, drawImage: function () {},
      save: function () {}, restore: function () {}, beginPath: function () {}, closePath: function () {},
      moveTo: function () {}, lineTo: function () {}, clip: function () {}, quadraticCurveTo: function () {},
      bezierCurveTo: function () {}, arc: function () {}, arcTo: function () {}, rect: function () {},
      fill: function () {}, stroke: function () {}, measureText: function () { return { width: 0 }; },
      fillText: function () {}, strokeText: function () {}, scale: function () {}, rotate: function () {},
      translate: function () {},
      createLinearGradient: function () { return { addColorStop: function () {} }; },
      createRadialGradient: function () { return { addColorStop: function () {} }; },
    };
  }

  function webglCtx(canvas) {
    var dbg = { UNMASKED_VENDOR_WEBGL: 0x9245, UNMASKED_RENDERER_WEBGL: 0x9246 };
    return {
      VENDOR: 0x1F00, RENDERER: 0x1F01, canvas: canvas,
      getExtension: function (name) { return name === 'WEBGL_debug_renderer_info' ? dbg : null; },
      getParameter: function (p) {
        if (p === dbg.UNMASKED_VENDOR_WEBGL || p === 0x1F00) return 'Google Inc. (Intel)';
        if (p === dbg.UNMASKED_RENDERER_WEBGL || p === 0x1F01)
          return 'ANGLE (Intel, Intel(R) UHD Graphics Direct3D11 vs_5_0 ps_5_0, D3D11)';
        return 0;
      },
      getSupportedExtensions: function () { return ['WEBGL_debug_renderer_info']; },
      createBuffer: function () { return {}; }, createTexture: function () { return {}; },
      createShader: function () { return {}; }, createProgram: function () { return {}; },
      bindBuffer: function () {}, bufferData: function () {}, bindTexture: function () {},
      viewport: function () {}, clear: function () {}, enable: function () {}, disable: function () {},
      drawArrays: function () {}, drawElements: function () {},
    };
  }

  function canvasElement() {
    var el = genericElement('canvas');
    el.width = 300; el.height = 150;
    el.toDataURL = function () { return 'data:image/png;base64,'; };
    el.toBlob = function (cb) { if (cb) cb(new Uint8Array(0)); };
    el.getContext = function (kind) {
      if (kind === '2d') return canvas2dCtx(el);
      if (kind === 'webgl' || kind === 'experimental-webgl' || kind === 'webgl2') return webglCtx(el);
      return null;
    };
    return el;
  }

  function createElement(tag) {
    var t = String(tag || '').toLowerCase();
    if (t === 'canvas') return canvasElement();
    if (t === 'iframe') {
      if (!iframeObject) {
        iframeObject = genericElement('iframe');
        iframeObject._load = [];
        iframeObject.addEventListener = function (type, cb) {
          if (type === 'load') iframeObject._load.push(cb);
        };
        iframeObject.removeEventListener = function () {};
        // contentWindow.postMessage 被 sdk 用于把 PoW proof 交给 iframe 内的
        // 采集器；这里模拟对方"收到后回一条 response 消息"。
        iframeObject.contentWindow = {
          postMessage: function (message, origin) {
            globalThis.__capturedProof = message && message.p ? String(message.p) : '';
            var result = null;
            // 常驻沙箱下 env.js 只跑一次，action/challenge 必须在调用时实时读 __input
            var live = {};
            try { live = JSON.parse(typeof __input === 'string' ? __input : '{}') || {}; } catch (e) {}
            if (live.action === 'solve') {
              result = {
                cachedChatReq: live.challenge,
                cachedProof: String(live.request_p || (message && message.p) || ''),
              };
            }
            var ev = {
              source: iframeObject.contentWindow,
              data: { type: 'response', requestId: message && message.requestId, result: result },
              origin: origin,
            };
            setTimeout(function () {
              var arr = (__listeners.get('message') || []).slice();
              for (var i = 0; i < arr.length; i++) { try { arr[i](ev); } catch (e) {} }
            }, 0);
          },
        };
      }
      return iframeObject;
    }
    if (t === 'script') {
      var s = genericElement('script');
      return s;
    }
    return genericElement(t);
  }

  // ---------- navigator ----------
  var navigatorObj = {
    userAgent: ua, language: langPrimary, languages: langList,
    hardwareConcurrency: Number(input.hardware_concurrency || 8),
    platform: navPlatform, vendor: navVendor,
    maxTouchPoints: Number(input.max_touch_points || 0),
    webdriver: false, onLine: true, cookieEnabled: true, doNotTrack: null,
    appCodeName: 'Mozilla', appName: 'Netscape', appVersion: '5.0', product: 'Gecko',
    productSub: '20030107', vendorSub: '',
    connection: { effectiveType: '4g', rtt: 50, downlink: 10, saveData: false },
    plugins: { length: 5 }, mimeTypes: { length: 2 },
    mediaDevices: { enumerateDevices: function () { return Promise.resolve([]); } },
    getBattery: function () { return Promise.resolve({ charging: true, chargingTime: 0, dischargingTime: Infinity, level: 1 }); },
    sendBeacon: function () { return true; },
    permissions: { query: function () { return Promise.resolve({ state: 'prompt' }); } },
  };
  if (input.device_memory != null && !isNaN(Number(input.device_memory))) {
    navigatorObj.deviceMemory = Number(input.device_memory);
  }
  if (ua.indexOf('Firefox') >= 0) navigatorObj.vendor = '';

  // ---------- crypto ----------
  var cryptoObj = {
    getRandomValues: function (arr) {
      var n = arr.length;
      var bytes = __goRandomBytes(n);
      for (var i = 0; i < n; i++) arr[i] = bytes[i];
      return arr;
    },
    randomUUID: function () { return __goRandomUUID(); },
  };
  cryptoObj.subtle = {
    digest: function (algo, data) { return __goDigest(algo, data); },
    // 以下 WebCrypto 原语若 sdk 真用到，会得到明确拒绝；实现期按实际报错补齐。
    importKey: function () { return Promise.reject(new Error('env.js: subtle.importKey 未实现')); },
    exportKey: function () { return Promise.reject(new Error('env.js: subtle.exportKey 未实现')); },
    sign: function () { return Promise.reject(new Error('env.js: subtle.sign 未实现')); },
    verify: function () { return Promise.reject(new Error('env.js: subtle.verify 未实现')); },
    generateKey: function () { return Promise.reject(new Error('env.js: subtle.generateKey 未实现')); },
    encrypt: function () { return Promise.reject(new Error('env.js: subtle.encrypt 未实现')); },
    decrypt: function () { return Promise.reject(new Error('env.js: subtle.decrypt 未实现')); },
  };
  var crypto = cryptoObj;

  // ---------- performance ----------
  var __t0 = __goNowMs();
  var performance = new Proxy({ __t0: __t0 }, {
    get: function (t, k) {
      if (k === 'now') return function () { return __goNowMs() - t.__t0; };
      if (k === 'timeOrigin') return t.__t0;
      if (k === 'jsHeapSizeLimit') return 4294967296;
      if (k === 'memory') return { jsHeapSizeLimit: 4294967296, totalJSHeapSize: 33423360, usedJSHeapSize: 16711680 };
      if (k === 'getEntriesByType') return function () { return []; };
      if (k === 'getEntriesByName') return function () { return []; };
      if (k === 'mark' || k === 'measure') return function () {};
      return t[k];
    },
  });

  // ---------- Intl（时区由 input 决定；goja 缺省无 Intl 时给最小实现） ----------
  if (typeof Intl === 'undefined') {
    globalThis.Intl = {};
  }
  if (!Intl.DateTimeFormat) {
    Intl.DateTimeFormat = function (locales, options) {
      this._opts = options || {};
      this._locales = locales;
    };
    Intl.DateTimeFormat.prototype.resolvedOptions = function () {
      return { locale: String(this._locales || langPrimary), calendar: 'gregory', numberingSystem: 'latn', timeZone: targetTz };
    };
    Intl.DateTimeFormat.prototype.format = function () { return ''; };
    Intl.DateTimeFormat.prototype.formatToParts = function () { return []; };
    Intl.DateTimeFormat.supportedLocalesOf = function () { return []; };
  } else {
    // goja 若自带 Intl，则把时区钉到 targetTz
    var OrigDTF = Intl.DateTimeFormat;
    var PatchedDTF = function (locales, options) {
      var inst = new OrigDTF(locales, options);
      var orig = inst.resolvedOptions.bind(inst);
      inst.resolvedOptions = function () { var r = orig(); r.timeZone = targetTz; return r; };
      return inst;
    };
    try { Object.setPrototypeOf(PatchedDTF, OrigDTF); } catch (e) {}
    PatchedDTF.prototype = OrigDTF.prototype;
    PatchedDTF.supportedLocalesOf = OrigDTF.supportedLocalesOf;
    Intl.DateTimeFormat = PatchedDTF;
  }

  // ---------- btoa/atob/unescape ----------
  if (typeof btoa === 'undefined') {
    globalThis.btoa = function (s) {
      var bytes = typeof TextEncoder !== 'undefined'
        ? new TextEncoder().encode(String(s))
        : String(s).split('').map(function (c) { return c.charCodeAt(0) & 0xff; });
      return __goBytesToB64(bytes);
    };
  }
  if (typeof atob === 'undefined') {
    globalThis.atob = function (s) {
      var bytes = __goB64ToBytes(String(s));
      var out = '';
      for (var i = 0; i < bytes.length; i++) out += String.fromCharCode(bytes[i]);
      return out;
    };
  }
  if (typeof unescape === 'undefined') {
    globalThis.unescape = function (s) {
      try { return decodeURIComponent(String(s).replace(/\+/g, ' ')); } catch (e) { return String(s); }
    };
  }

  // ---------- URL / URLSearchParams（goja 无内置，纯 JS 最小实现） ----------
  if (typeof URL === 'undefined') {
    globalThis.URL = function URL(input, base) {
      input = String(input);
      if (base !== undefined && !/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(input)) {
        input = String(base).replace(/\/+$/, '') + '/' + input.replace(/^\//, '');
      }
      var m = input.match(/^([a-zA-Z][a-zA-Z0-9+.-]*:)?\/\/([^/?#]*)([^?#]*)?(\?[^#]*)?(#.*)?$/);
      var host = m ? m[2] : '';
      var at = host.indexOf('@');
      if (at >= 0) host = host.slice(at + 1);
      var u = {
        slug: input,
        protocol: m && m[1] ? m[1] : '',
        host: host,
        hostname: host.replace(/:\d+$/, ''),
        port: (host.match(/:(\d+)$/) || [])[1] || '',
        pathname: m && m[3] ? m[3] : '/',
        search: m && m[4] ? m[4] : '',
        hash: m && m[5] ? m[5] : '',
      };
      u.origin = u.protocol + '//' + u.host;
      u.href = input;
      u.searchParams = new URLSearchParams(u.search);
      u.toString = function () { return u.href; };
      return u;
    };
  }
  if (typeof URLSearchParams === 'undefined') {
    globalThis.URLSearchParams = function URLSearchParams(init) {
      var pairs = [];
      if (init) {
        String(init).replace(/^\?/, '').split('&').forEach(function (kv) {
          if (!kv) return;
          var i = kv.indexOf('=');
          var k = i >= 0 ? kv.slice(0, i) : kv;
          var v = i >= 0 ? kv.slice(i + 1) : '';
          try { k = decodeURIComponent(k); } catch (e) {}
          try { v = decodeURIComponent(v); } catch (e) {}
          pairs.push([k, v]);
        });
      }
      var sp = {
        get: function (k) { for (var i = 0; i < pairs.length; i++) if (pairs[i][0] === k) return pairs[i][1]; return null; },
        getAll: function (k) { return pairs.filter(function (p) { return p[0] === k; }).map(function (p) { return p[1]; }); },
        has: function (k) { return sp.get(k) !== null; },
        set: function (k, v) { sp['delete'](k); pairs.push([k, v]); },
        append: function (k, v) { pairs.push([k, v]); },
        'delete': function (k) { pairs = pairs.filter(function (p) { return p[0] !== k; }); },
        forEach: function (cb) { pairs.forEach(function (p) { cb(p[1], p[0]); }); },
        toString: function () {
          return pairs.map(function (p) {
            return encodeURIComponent(p[0]) + '=' + encodeURIComponent(p[1]);
          }).join('&');
        },
      };
      return sp;
    };
  }

  // ---------- TextEncoder / TextDecoder（纯 JS，不依赖宿主） ----------
  if (typeof TextEncoder === 'undefined') {
    globalThis.TextEncoder = function TextEncoder() {};
    TextEncoder.prototype.encode = function (s) {
      s = String(s);
      var out = [];
      for (var i = 0; i < s.length; i++) {
        var c = s.charCodeAt(i);
        if (c < 0x80) out.push(c);
        else if (c < 0x800) out.push(0xc0 | (c >> 6), 0x80 | (c & 0x3f));
        else if (c >= 0xd800 && c <= 0xdbff && i + 1 < s.length) {
          var c2 = s.charCodeAt(i + 1);
          if (c2 >= 0xdc00 && c2 <= 0xdfff) {
            var cp = 0x10000 + ((c - 0xd800) << 10) + (c2 - 0xdc00);
            out.push(0xf0 | (cp >> 18), 0x80 | ((cp >> 12) & 0x3f), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
            i++;
          } else out.push(0xef, 0xbf, 0xbd);
        } else if (c >= 0xd800 && c <= 0xdfff) out.push(0xef, 0xbf, 0xbd);
        else out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 0x3f), 0x80 | (c & 0x3f));
      }
      var u8 = new Uint8Array(out.length);
      for (var j = 0; j < out.length; j++) u8[j] = out[j];
      return u8;
    };
  }
  if (typeof TextDecoder === 'undefined') {
    globalThis.TextDecoder = function TextDecoder(enc) { this.__enc = (enc || 'utf-8').toLowerCase(); };
    TextDecoder.prototype.decode = function (bytes) {
      var a = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes.buffer || bytes);
      var s = '';
      for (var i = 0; i < a.length; i++) s += String.fromCharCode(a[i]);
      return s;
    };
  }

  // ---------- 全局与 window 互通 ----------
  var screen = {
    width: screenW, height: screenH, availWidth: screenW, availHeight: screenH,
    colorDepth: 24, pixelDepth: 24, orientation: { type: 'landscape-primary', angle: 0 },
  };
  var location = {
    href: 'https://auth.openai.com/', origin: 'https://auth.openai.com', protocol: 'https:',
    host: 'auth.openai.com', hostname: 'auth.openai.com', port: '', pathname: '/', search: '', hash: '',
    assign: function () {}, replace: function () {}, reload: function () {},
  };
  var document = {
    readyState: 'complete', hidden: false, visibilityState: 'visible',
    referrer: 'https://auth.openai.com/',
    URL: 'https://auth.openai.com/', documentURI: 'https://auth.openai.com/',
    location: location,
    cookie: did ? 'oai-did=' + encodeURIComponent(did) : '',
    title: '', characterSet: 'UTF-8', contentType: 'text/html',
    scripts: [],
    currentScript: { src: 'https://sentinel.openai.com/sentinel/sdk.js', getAttribute: function () { return null; } },
    documentElement: genericElement('html'),
    body: genericElement('body'),
    head: genericElement('head'),
    createElement: createElement,
    createElementNS: function (ns, tag) { return createElement(tag); },
    createDocumentFragment: function () { return genericElement('fragment'); },
    createTextNode: function (text) { return { nodeType: 3, textContent: String(text) }; },
    createComment: function (text) { return { nodeType: 8, textContent: String(text) }; },
    querySelector: function () { return null; },
    querySelectorAll: function () { return []; },
    getElementById: function () { return null; },
    getElementsByTagName: function (tag) { return String(tag).toLowerCase() === 'script' ? document.scripts : []; },
    getElementsByClassName: function () { return []; },
    addEventListener: addListener, removeEventListener: removeListener,
    dispatchEvent: function (type, init) { return dispatchEvent(type, init); },
  };
  document.documentElement.clientWidth = screenW;
  document.documentElement.clientHeight = screenH;
  document.body.appendChild = function (child) {
    this.children.push(child);
    child.parentNode = this;
    if (child === iframeObject) {
      setTimeout(function () {
        var arr = (iframeObject._load || []).slice();
        for (var i = 0; i < arr.length; i++) { try { arr[i](); } catch (e) {} }
      }, 1);
    }
    return child;
  };

  var history = {
    length: 1, state: null,
    back: function () {}, forward: function () {}, go: function () {},
    pushState: function () {}, replaceState: function () {},
  };

  var navigator = navigatorObj;

  // 全局挂载（window 已由 goja_host 或此处建立）
  var g = globalThis;
  g.localStorage = localStorage;
  g.sessionStorage = sessionStorage;
  g.document = document;
  g.navigator = navigator;
  g.screen = screen;
  g.location = location;
  g.history = history;
  g.crypto = crypto;
  g.performance = performance;
  g.origin = 'https://auth.openai.com';
  g.innerWidth = screenW; g.innerHeight = screenH;
  g.outerWidth = screenW; g.outerHeight = screenH + 80;
  g.devicePixelRatio = Number(input.device_pixel_ratio || 1);
  g.scrollX = 0; g.scrollY = 0; g.pageXOffset = 0; g.pageYOffset = 0;
  g.chrome = { runtime: {}, app: {} };
  g.CSS = { supports: function () { return true; } };
  g.getComputedStyle = function () { return { getPropertyValue: function () { return ''; } }; };
  g.matchMedia = function (query) {
    return {
      media: String(query || ''), matches: false, onchange: null,
      addListener: function () {}, removeListener: function () {},
      addEventListener: function () {}, removeEventListener: function () {},
      dispatchEvent: function () { return false; },
    };
  };
  if (typeof g.fetch === 'undefined') {
    g.fetch = function () { return Promise.reject(new Error('env.js: fetch 不应被调用')); };
  }
  if (typeof g.postMessage === 'undefined') g.postMessage = function () {};
  if (typeof g.queueMicrotask === 'undefined') {
    g.queueMicrotask = function (cb) { Promise.resolve().then(cb); };
  }
  if (typeof g.requestAnimationFrame === 'undefined') {
    g.requestAnimationFrame = function (cb) { return setTimeout(function () { cb(__goNowMs()); }, 16); };
    g.cancelAnimationFrame = function (id) { clearTimeout(id); };
  }
  if (typeof g.requestIdleCallback === 'undefined') {
    g.requestIdleCallback = function (cb) {
      if (typeof cb === 'function') cb({ didTimeout: false, timeRemaining: function () { return 50; } });
      return 1;
    };
    g.cancelIdleCallback = function () {};
  }
  if (typeof g.addEventListener === 'undefined') {
    g.addEventListener = addListener;
    g.removeEventListener = removeListener;
    g.dispatchEvent = function (type, init) { return dispatchEvent(type, init); };
  }
  if (typeof g.MessageChannel === 'undefined') {
    g.MessageChannel = function () {
      this.port1 = { postMessage: function () {}, addEventListener: function () {}, removeEventListener: function () {}, start: function () {}, close: function () {} };
      this.port2 = { postMessage: function () {}, addEventListener: function () {}, removeEventListener: function () {}, start: function () {}, close: function () {} };
    };
  }
  if (typeof g.Event === 'undefined') {
    g.Event = function (type, init) {
      this.type = String(type);
      this.bubbles = !!(init && init.bubbles);
      this.cancelable = !!(init && init.cancelable);
    };
  }
  if (typeof g.CustomEvent === 'undefined') {
    g.CustomEvent = function (type, init) {
      this.type = String(type);
      this.detail = init && Object.prototype.hasOwnProperty.call(init, 'detail') ? init.detail : null;
    };
  }
  if (typeof g.indexedDB === 'undefined') {
    g.indexedDB = {
      open: function () { return { onerror: null, onsuccess: null, onupgradeneeded: null, result: {}, error: null }; },
      deleteDatabase: function () { return {}; },
    };
  }
  if (typeof g.Worker === 'undefined') {
    g.Worker = function () { this.postMessage = function () {}; this.terminate = function () {}; };
  }
  if (typeof g.XMLHttpRequest === 'undefined') {
    g.XMLHttpRequest = function () {
      this.readyState = 0; this.status = 0; this.responseText = '';
      this.open = function () {}; this.send = function () {};
      this.setRequestHeader = function () {}; this.abort = function () {};
      this.addEventListener = function () {};
    };
  }
  if (typeof g.WebSocket === 'undefined') {
    g.WebSocket = function (url) { this.url = url; this.readyState = 3; this.close = function () {}; this.send = function () {}; };
    WebSocket.CONNECTING = 0; WebSocket.OPEN = 1; WebSocket.CLOSING = 2; WebSocket.CLOSED = 3;
  }
  if (typeof g.Notification === 'undefined') { g.Notification = function () {}; g.Notification.permission = 'default'; }
  if (typeof g.OfflineAudioContext === 'undefined') {
    g.OfflineAudioContext = function () {
      this.startRendering = function () {
        return Promise.resolve({ getChannelData: function () { return new Float32Array(0); } });
      };
    };
  }

  g.window = g; g.self = g; g.top = g; g.parent = g;
})();

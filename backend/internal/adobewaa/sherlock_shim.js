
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

  // resource timing — forter 的 WPTBlocked 检查(m0R)要求发出过的 URL 出现在
  // performance.getEntriesByType('resource') 里,空表 = 每次发送都被判 blocked。
  const __resBuf = [];
  globalThis.__pushRes = function (url, it) {
    try {
      if (__resBuf.length < 500) __resBuf.push({
        name: String(url), entryType: 'resource', initiatorType: it || 'xmlhttprequest',
        startTime: performance.now(), duration: 40 + Math.random() * 180,
        transferSize: 0, encodedBodySize: 0, decodedBodySize: 0,
        redirectStart: 0, redirectEnd: 0, fetchStart: 0, domainLookupStart: 0,
        domainLookupEnd: 0, connectStart: 0, connectEnd: 0, secureConnectionStart: 0,
        requestStart: 0, responseStart: 0, responseEnd: 0, workerStart: 0,
        serverTiming: [], toJSON: function () { return this; },
      });
    } catch (_) {}
  };
  try {
    const _get = performance.getEntriesByType && performance.getEntriesByType.bind(performance);
    const _getName = performance.getEntriesByName && performance.getEntriesByName.bind(performance);
    performance.getEntriesByType = function (t) {
      const base = _get ? (_get(t) || []) : [];
      if (t === 'resource') return base.concat(__resBuf);
      return base;
    };
    performance.getEntriesByName = function (n, t) {
      const base = _getName ? (_getName(n, t) || []) : [];
      return base.concat(__resBuf.filter(e => e.name === n));
    };
    performance.getEntries = function () {
      const base = _get ? ((_get('resource') || [])) : [];
      return base.concat(__resBuf);
    };
  } catch (e) {}
  const __netRaw = netRequest;
  const netRequestW = function (msg, cb) {
    try { const m = JSON.parse(msg); if (m && m.url) __pushRes(m.url, (m.method || 'GET') === 'GET' ? 'fetch' : 'xmlhttprequest'); } catch (_) {}
    return __netRaw(msg, cb);
  };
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

  // __setG:shape 表里很多全局是 defineProperty 装的不可写/不可构造 WebIDL
  // 接口(如 CompressionStream),直接赋值会静默失败——必须强制覆盖。
  const __setG = (k, v) => {
    try { Object.defineProperty(globalThis, k, { value: v, writable: true, configurable: true }); } catch (_) { try { globalThis[k] = v; } catch (__) {} }
    try { Object.defineProperty(window, k, { value: v, writable: true, configurable: true }); } catch (_) {}
  };

  // document state
  try { Object.defineProperty(document, 'readyState', { get: () => 'complete', configurable: true }); } catch(e) {}
  // AbortController/AbortSignal 桩 —— fetch/cancel 路径要
  try {
    __setG('AbortSignal', globalThis.AbortSignal || class { constructor() { this.aborted = false; this._l = []; } static abort() { const o = new (globalThis.AbortSignal || Object)(); o.aborted = true; return o; } addEventListener(t, f) { (this._l.push(f)); } removeEventListener() {} });
    __setG('AbortController', globalThis.AbortController || class {
      constructor() { this.signal = new (globalThis.AbortSignal || Object)(); }
      abort() { this.signal.aborted = true; (this.signal._l || []).forEach(f => { try { f({ type: 'abort' }); } catch (_) {} }); }
    });
  } catch (_) {}
  // Document.importNode —— sherlock/bfp 拷贝节点用,直接浅克隆
  try {
    if (typeof document.importNode !== 'function') {
      document.importNode = function (node, deep) {
        try {
          const tag = String(node && (node.nodeName || node.tagName) || 'div').replace(/^#/, '').toLowerCase();
          const el = document.createElement(/^\w+$/.test(tag) ? tag : 'div');
          if (node && node.attrs) for (const [k, v] of Object.entries(node.attrs)) { try { el.setAttribute(k, v); } catch (_) {} }
          if (deep && node && node.childNodes) for (const c of node.childNodes) { try { el.appendChild(document.importNode(c, true)); } catch (_) {} }
          return el;
        } catch (_) { return node; }
      };
    }
  } catch (_) {}
  // imacros 探测扩展会在非元素对象上裸调 target.getAttribute——兜底返回 null
  for (const __o of [window, document]) {
    try { if (typeof __o.getAttribute !== 'function') __o.getAttribute = function () { return null; }; } catch (_) {}
    try { if (typeof __o.setAttribute !== 'function') __o.setAttribute = function () {}; } catch (_) {}
    try { if (typeof __o.hasAttribute !== 'function') __o.hasAttribute = function () { return false; }; } catch (_) {}
  }
  try { Object.defineProperty(document, 'visibilityState', { get: () => 'visible', configurable: true }); } catch(e) {}
  try { Object.defineProperty(document, 'hidden', { get: () => false, configurable: true }); } catch(e) {}
  try { document.hasFocus = () => true; } catch(e) {}

  // ftr__ — forter 外层引导脚本(我们直接跑 sn/script.js 没跑它)挂在
  // window 上的配置/回调对象:getSiteConfigEntry 在事件发送路径被裸调用,
  // 缺了会让 EventFlusher 静默炸、/events 永远发不出去。未知成员给
  // 万能函数桩,写属性照常落地。
  try {
    if (!window.ftr__) {
      const __ftrFn = function () { return undefined; };
      const __ftrBase = {
        getSiteConfigEntry: function () { return undefined; },
        iea: __ftrFn, ica: __ftrFn, insertErrorAction: __ftrFn,
        writeLog: __ftrFn, logError: __ftrFn,
        BI: { options: { user: {} }, errors: [] },
        nopx: false,
        JSON3: JSON,
        // ftr__.utils.request — pow 扩展靠它把 PoW 解回传 forter(缺了
        // pow 槽永远空,token 没有 <rand>=-<n>-v2 签名段);success 要拿到
        // JSON 解析后的对象(cdn123 响应用 .c/.d 字段传挑战)。
        // utils.md5 —— worker 源码用 self.md5=t0.utils.md5.toString() 拼,
        // 必须是可序列化的真实现。
        utils: {
          md5: function md5(input) {
            function l(a, b) { return (a << b) | (a >>> (32 - b)); }
            function k(x, y) { var i, t; x &= 2147483648; y &= 2147483648; var x8 = x & 1073741824, y8 = y & 1073741824; t = (x & 1073741823) + (y & 1073741823); return x8 & y8 ? t ^ 2147483648 ^ x ^ y : x8 | y8 ? t & 1073741824 ? t ^ 3221225472 ^ x ^ y : t ^ 1073741824 ^ x ^ y : t ^ x ^ y; }
            function F(x, y, z) { return (x & y) | (~x & z); }
            function G(x, y, z) { return (x & z) | (y & ~z); }
            function H(x, y, z) { return x ^ y ^ z; }
            function I(x, y, z) { return y ^ (x | ~z); }
            function ff(a, b, c, d, x, s, t) { return k(l(k(k(a, F(b, c, d)), k(x, t)), s), b); }
            function gg(a, b, c, d, x, s, t) { return k(l(k(k(a, G(b, c, d)), k(x, t)), s), b); }
            function hh(a, b, c, d, x, s, t) { return k(l(k(k(a, H(b, c, d)), k(x, t)), s), b); }
            function ii(a, b, c, d, x, s, t) { return k(l(k(k(a, I(b, c, d)), k(x, t)), s), b); }
            function toWords(s) { var w = [], n = s.length, i; for (i = 0; i < n - (n % 4); i += 4) w[i >> 2] = s.charCodeAt(i) | s.charCodeAt(i + 1) << 8 | s.charCodeAt(i + 2) << 16 | s.charCodeAt(i + 3) << 24; switch (n % 4) { case 0: w[i >> 2] = 128; break; case 1: w[i >> 2] = s.charCodeAt(i) | 32768; break; case 2: w[i >> 2] = s.charCodeAt(i) | s.charCodeAt(i + 1) << 8 | 8388608; break; case 3: w[i >> 2] = s.charCodeAt(i) | s.charCodeAt(i + 1) << 8 | s.charCodeAt(i + 2) << 16 | 2147483648; } while (w.length % 16 !== 14) w.push(0); w.push(n << 3); w.push(n >>> 29); return w; }
            function hexN(x) { var r = '', v, j; for (j = 0; j < 4; j++) { v = (x >>> (j * 8)) & 255; r += (v < 16 ? '0' : '') + v.toString(16); } return r; }
            var s = unescape(encodeURIComponent(String(input))), x = toWords(s), a = 1732584193, b = 4023233417, c = 3569144832, d = 271733878, i;
            var S = [7, 12, 17, 22, 5, 9, 14, 20, 4, 11, 16, 23, 6, 10, 15, 21];
            for (i = 0; i < x.length; i += 16) {
              var oa = a, ob = b, oc = c, od = d;
              a = ff(a, b, c, d, x[i + 0], S[0], 3614090360); d = ff(d, a, b, c, x[i + 1], S[1], 3905402710); c = ff(c, d, a, b, x[i + 2], S[2], 606105819); b = ff(b, c, d, a, x[i + 3], S[3], 3250441966);
              a = ff(a, b, c, d, x[i + 4], S[0], 4118548399); d = ff(d, a, b, c, x[i + 5], S[1], 1200080426); c = ff(c, d, a, b, x[i + 6], S[2], 2821735955); b = ff(b, c, d, a, x[i + 7], S[3], 4249261313);
              a = ff(a, b, c, d, x[i + 8], S[0], 1770035416); d = ff(d, a, b, c, x[i + 9], S[1], 2336552879); c = ff(c, d, a, b, x[i + 10], S[2], 4294925233); b = ff(b, c, d, a, x[i + 11], S[3], 2304563134);
              a = ff(a, b, c, d, x[i + 12], S[0], 1804603682); d = ff(d, a, b, c, x[i + 13], S[1], 4254626195); c = ff(c, d, a, b, x[i + 14], S[2], 2792965006); b = ff(b, c, d, a, x[i + 15], S[3], 1236535329);
              a = gg(a, b, c, d, x[i + 1], S[4], 4129170786); d = gg(d, a, b, c, x[i + 6], S[5], 3225465664); c = gg(c, d, a, b, x[i + 11], S[6], 643717713); b = gg(b, c, d, a, x[i + 0], S[7], 3921069994);
              a = gg(a, b, c, d, x[i + 5], S[4], 3593408605); d = gg(d, a, b, c, x[i + 10], S[5], 38016083); c = gg(c, d, a, b, x[i + 15], S[6], 3634488961); b = gg(b, c, d, a, x[i + 4], S[7], 3889429448);
              a = gg(a, b, c, d, x[i + 9], S[4], 568446438); d = gg(d, a, b, c, x[i + 14], S[5], 3275163606); c = gg(c, d, a, b, x[i + 3], S[6], 4107603335); b = gg(b, c, d, a, x[i + 8], S[7], 1163531501);
              a = gg(a, b, c, d, x[i + 13], S[4], 2850285829); d = gg(d, a, b, c, x[i + 2], S[5], 4243563512); c = gg(c, d, a, b, x[i + 7], S[6], 1735328473); b = gg(b, c, d, a, x[i + 12], S[7], 2368359562);
              a = hh(a, b, c, d, x[i + 5], S[8], 4294588738); d = hh(d, a, b, c, x[i + 8], S[9], 2272392833); c = hh(c, d, a, b, x[i + 11], S[10], 1839030562); b = hh(b, c, d, a, x[i + 14], S[11], 4259657740);
              a = hh(a, b, c, d, x[i + 1], S[8], 2763975236); d = hh(d, a, b, c, x[i + 4], S[9], 1272893353); c = hh(c, d, a, b, x[i + 7], S[10], 4139469664); b = hh(b, c, d, a, x[i + 10], S[11], 3200236656);
              a = hh(a, b, c, d, x[i + 13], S[8], 681279174); d = hh(d, a, b, c, x[i + 0], S[9], 3936430074); c = hh(c, d, a, b, x[i + 3], S[10], 3572445317); b = hh(b, c, d, a, x[i + 6], S[11], 76029189);
              a = hh(a, b, c, d, x[i + 9], S[8], 3654602809); d = hh(d, a, b, c, x[i + 12], S[9], 3873151461); c = hh(c, d, a, b, x[i + 15], S[10], 530742520); b = hh(b, c, d, a, x[i + 2], S[11], 3299628645);
              a = ii(a, b, c, d, x[i + 0], S[12], 4096336452); d = ii(d, a, b, c, x[i + 7], S[13], 1126891415); c = ii(c, d, a, b, x[i + 14], S[14], 2878612391); b = ii(b, c, d, a, x[i + 5], S[15], 4237533241);
              a = ii(a, b, c, d, x[i + 12], S[12], 1700485571); d = ii(d, a, b, c, x[i + 3], S[13], 2399980690); c = ii(c, d, a, b, x[i + 10], S[14], 4293915773); b = ii(b, c, d, a, x[i + 1], S[15], 2240044497);
              a = ii(a, b, c, d, x[i + 8], S[12], 1873313359); d = ii(d, a, b, c, x[i + 15], S[13], 4264355552); c = ii(c, d, a, b, x[i + 6], S[14], 2734768916); b = ii(b, c, d, a, x[i + 13], S[15], 1309151649);
              a = ii(a, b, c, d, x[i + 4], S[12], 4149444226); d = ii(d, a, b, c, x[i + 11], S[13], 3174756917); c = ii(c, d, a, b, x[i + 2], S[14], 718787259); b = ii(b, c, d, a, x[i + 9], S[15], 3951481745);
              a = k(a, oa); b = k(b, ob); c = k(c, oc); d = k(d, od);
            }
            return hexN(a) + hexN(b) + hexN(c) + hexN(d);
          },
          request: function (opts) {
            try {
              const xhr = new XMLHttpRequest();
              xhr.open(String(opts.method || 'GET').toUpperCase(), String(opts.url), true);
              xhr.timeout = opts.timeout || 10000;
              if (typeof opts.beforeSend === 'function') { try { opts.beforeSend(xhr); } catch (_) {} }
              xhr.onload = function () {
                let r = xhr.responseText;
                try { r = JSON.parse(r); } catch (_) {}
                try { typeof opts.success === 'function' && opts.success(r); } catch (_) {}
              };
              xhr.onerror = function () { try { typeof opts.error === 'function' && opts.error(xhr, 'error', null, xhr.status); } catch (_) {} };
              xhr.ontimeout = function () { try { typeof opts.error === 'function' && opts.error(xhr, 'timeout', null, 0); } catch (_) {} };
              xhr.send(opts.body != null ? opts.body : null);
            } catch (e) {
              try { typeof opts.error === 'function' && opts.error(null, 'error', e, 0); } catch (_) {}
            }
          },
        },
      };
      window.ftr__ = new Proxy(__ftrBase, {
        get(t, k) { if (typeof k === 'symbol') return undefined; if (k in t) return t[k]; return __ftrFn; },
        set(t, k, v) { t[k] = v; return true; },
        has() { return true; },
      });
    }
  } catch (e) { try { window.ftr__ = {}; } catch (_) {} }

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

  // bfp_capture: fill components that the VM cannot compute (undefined -> dropped -> server 400)
  const __BFP_TPL = {"fonts":["Arial","Arial Narrow","Calibri","Calibri Light","Cambria","Cambria Math","Candara","Comic Sans MS","Consolas","Constantia","Corbel","Courier","Courier New","Franklin Gothic Medium","Gabriola","Georgia","Helvetica","Impact","Lucida Console","Lucida Sans Unicode","Marlett","Microsoft Himalaya","Microsoft Sans Serif","Microsoft Tai Le","Microsoft Yi Baiti","MingLiU-ExtB","Mongolian Baiti","MS Gothic","MS PGothic","MT Extra","Palatino Linotype","PMingLiU-ExtB","SimHei","SimSun","SimSun-ExtB","Symbol","Tahoma","Times New Roman","Trebuchet MS","Verdana","Webdings","Wingdings","Franklin Gothic","MS UI Gothic","Segoe UI Light","Gadugi","Myanmar Text","Nirmala UI","Leelawadee UI","Javanese Text","Segoe UI Emoji","Segoe MDL2 Assets","Bahnschrift","Ink Free","Segoe Fluent Icons"],"audio":124.04347527516074,"deviceMemory":8,"vendorFlavors":["mozilla"],"monochrome":0,"reducedTransparency":false,"mathml":{"x":8.0001220703125,"y":8.000015258789062,"width":2084.3125,"height":329.8125,"top":8.000015258789062,"right":2092.3126220703125,"bottom":337.81251525878906,"left":8.0001220703125,"font":"math"},"clientRect":{"selection":{"x":22.546859741210938,"y":-342.5471496582031,"width":168,"height":23,"top":-342.5471496582031,"right":190.54685974121094,"bottom":-319.5471496582031,"left":22.546859741210938},"progress":{"x":262.5472106933594,"y":441.3905029296875,"width":164,"height":20,"top":441.3905029296875,"right":426.5472106933594,"bottom":461.3905029296875,"left":262.5472106933594},"summary":{"x":262.5467834472656,"y":63.45306396484375,"width":71.609375,"height":82,"top":63.45306396484375,"right":334.1561584472656,"bottom":145.45306396484375,"left":262.5467834472656},"button":{"x":262.54705810546875,"y":-101.54696655273438,"width":20,"height":10,"top":-101.54696655273438,"right":282.54705810546875,"bottom":-91.54696655273438,"left":262.54705810546875},"table":{"x":64.51565551757812,"y":8.000068664550781,"width":96.375,"height":206,"top":8.000068664550781,"right":160.89065551757812,"bottom":214.00006866455078,"left":64.51565551757812},"simpletext":{"x":20.10943603515625,"y":513.999755859375,"width":264.890625,"height":37.9375,"top":513.999755859375,"right":285.00006103515625,"bottom":551.937255859375,"left":20.10943603515625},"transformedText":{"x":7.999969482421875,"y":354.7091369628906,"width":277,"height":218.58114624023438,"top":354.7091369628906,"right":284.9999694824219,"bottom":573.290283203125,"left":7.999969482421875}},"browserDetails":{"private":false,"name":"Firefox","version":"152.0","platform":"win","detailedName":"firefox"},"speech":{"numVoices":23,"voices":["Microsoft Ayumi - Japanese (Japan) ja-JP","Microsoft Haruka - Japanese (Japan) ja-JP","Microsoft Ichiro - Japanese (Japan) ja-JP","Microsoft Sayaka - Japanese (Japan) ja-JP","Google Deutsch de-DE","Google US English en-US","Google UK English Female en-GB","Google UK English Male en-GB","Google español es-ES","Google español de Estados Unidos es-US","Google français fr-FR","Google हिन्दी hi-IN","Google Bahasa Indonesia id-ID","Google italiano it-IT","Google 日本語 ja-JP","Google 한국의 ko-KR","Google Nederlands nl-NL","Google polski pl-PL","Google português do Brasil pt-BR","Google русский ru-RU","Google 普通话（中国大陆） zh-CN","Google 粤語（香港） zh-HK","Google 國語（臺灣） zh-TW"]},"fontPreferences":{"default":152.609375,"apple":152.609375,"serif":152.609375,"sans":152.609375,"mono":119,"min":9.546875,"system":161.296875},"screenFrame":[0,0,50,0],"openDatabase":false,"architecture":255};
  const __bfpFix = (body) => {
    try {
      const o = JSON.parse(body);
      for (const k of Object.keys(__BFP_TPL)) { if (o[k] === undefined || k === 'fontPreferences' || k === 'screenFrame' || k === 'openDatabase' || k === 'architecture') o[k] = JSON.parse(JSON.stringify(__BFP_TPL[k])); }
      if (o.headless && o.headless.chromium === false) o.headless.chromium = true;
      return JSON.stringify(o);
    } catch (e) { return body; }
  };
  // WebCrypto: native Go-backed digest/encrypt/decrypt/sign (dom_ext stubs return zeros)
  try {
    const sub = globalThis.crypto && globalThis.crypto.subtle;
    if (sub && typeof __subtle === 'function') {
      const u8 = (d) => d instanceof ArrayBuffer ? new Uint8Array(d) : ArrayBuffer.isView(d) ? new Uint8Array(d.buffer, d.byteOffset, d.byteLength) : new Uint8Array(0);
      const toB64 = (d) => { const a = u8(d); let s = ''; for (let i = 0; i < a.length; i += 0x2000) s += String.fromCharCode.apply(null, a.subarray(i, i + 0x2000)); return btoa(s); };
      const fromB64 = (s) => { const bs = atob(s); const a = new Uint8Array(bs.length); for (let i = 0; i < bs.length; i++) a[i] = bs.charCodeAt(i); return a.buffer; };
      const nm = (a) => String(typeof a === 'string' ? a : (a && a.name) || '');
      const hn = (a) => { const h = a && a.hash; return String(typeof h === 'string' ? h : (h && h.name) || ''); };
      const call = (req) => { const r = __subtle(JSON.stringify(req)); if (r && r.error) throw new Error(r.error); return fromB64(r.b64); };
      const mkKey = (type, algorithm, raw, extractable, usages) => ({ type, extractable: !!extractable, algorithm, usages: Array.from(usages || []), __raw: raw });
      const define = (n, f) => { try { Object.defineProperty(sub, n, { value: f, configurable: true, writable: true, enumerable: true }); } catch (_) { sub[n] = f; } };
      const wrap = (f) => function () { try { return Promise.resolve(f.apply(this, arguments)); } catch (e) { return Promise.reject(e); } };
      define('digest', wrap((algo, data) => call({ op: 'digest', hash: nm(algo), data: toB64(data) })));
      define('importKey', wrap((format, keyData, algo, extractable, usages) => {
        const name = nm(algo);
        if (format === 'jwk') { let k = String((keyData && keyData.k) || '').replace(/-/g, '+').replace(/_/g, '/'); while (k.length % 4) k += '='; return mkKey('secret', { name }, k, extractable, usages); }
        const isPub = format === 'spki';
        return mkKey(isPub ? 'public' : 'secret', { name, hash: hn(algo) ? { name: hn(algo) } : undefined, length: format === 'raw' ? u8(keyData).length * 8 : undefined }, toB64(keyData), extractable, usages);
      }));
      define('generateKey', wrap((algo, extractable, usages) => {
        const len = ((algo && algo.length) || 256) / 8; const b = new Uint8Array(len); crypto.getRandomValues(b);
        return mkKey('secret', { name: nm(algo), length: len * 8 }, toB64(b), extractable, usages);
      }));
      define('exportKey', wrap((format, key) => fromB64(key.__raw)));
      const enc = (op) => wrap((algo, key, data) => (op === 'encrypt' && nm(algo) === 'AES-GCM' && u8(data).length > 1000 ? (globalThis.__fortLog('GCM-PLAIN ' + new TextDecoder().decode(u8(data))), 0) : 0, call({
        op, name: nm(algo), hash: hn(algo) || hn(key.algorithm), key: key.__raw, data: toB64(data),
        iv: algo.iv ? toB64(algo.iv) : '', counter: algo.counter ? toB64(algo.counter) : '',
        aad: algo.additionalData ? toB64(algo.additionalData) : '', label: algo.label ? toB64(algo.label) : '',
        tagLength: algo.tagLength || 0,
      })));
      define('encrypt', enc('encrypt'));
      define('decrypt', enc('decrypt'));
      define('sign', wrap((algo, key, data) => call({ op: 'sign', hash: hn(key.algorithm) || hn(algo), key: key.__raw, data: toB64(data) })));
    }
  } catch (e) { try { globalThis.__fortLog('subtle shim err ' + e.message); } catch (_) {} }

  // fetch shim
  globalThis.fetch = function (url, opts) {
    opts = opts || {};
    if (/bfp_capture/.test(String(url)) && typeof opts.body === 'string') opts = Object.assign({}, opts, { body: __bfpFix(opts.body) });
    try { globalThis.__fortLog && globalThis.__fortLog('FC-REQ ' + (opts.method || 'GET') + ' ' + String(url).slice(0, 140)); } catch (_) {}
    try { if (/bfp_capture/.test(String(url))) globalThis.__fortLog('BFP-BODY len=' + String(opts.body || '').length + ' hdr=' + JSON.stringify(opts.headers || {}) + ' body=' + String(opts.body || '').slice(0, 30000)); } catch (_) {}
    try { if (/amsterdam\/log/.test(String(url)) && String(opts.body || '').length) globalThis.__fortLog('AMS-BODY ' + String(opts.body).slice(0, 900)); } catch (_) {}
    return new Promise((resolve, reject) => {
      let bodyB64 = null;
      if (opts.body != null) {
        bodyB64 = typeof opts.body === 'string'
          ? safeB64(opts.body)
          : btoa(String(opts.body));
      }
      const headers = {};
      for (const [k, v] of Object.entries(opts.headers || {})) headers[k] = v;
      netRequestW(JSON.stringify({ method: opts.method || 'GET', url: String(url), headers, bodyB64 }), (respJSON) => {
        try {
        const r = JSON.parse(respJSON);
        if (r.error) return reject(new TypeError('NetworkError: ' + r.error));
        const text = r.bodyText || '';
        const hdrs = r.headers || {};
        try { if (!/\.js(\?|$)|\.css|amsterdam\/log/.test(String(url))) globalThis.__fortLog('FC-RESP ' + r.status + ' ' + String(url).slice(0, 80) + ' ' + text.slice(0, 160)); } catch (_) {}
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

  const __bodyB64 = (body) => {
    if (body == null) return null;
    if (typeof body === 'string') return safeB64(body);
    if (body && typeof body.__bytes === 'function') {
      const u = body.__bytes(); let t = '';
      for (let i = 0; i < u.length; i++) t += String.fromCharCode(u[i]);
      return btoa(t);
    }
    if (body instanceof ArrayBuffer) { const u = new Uint8Array(body); let t = ''; for (let i = 0; i < u.length; i++) t += String.fromCharCode(u[i]); return btoa(t); }
    if (typeof ArrayBuffer.isView === 'function' && ArrayBuffer.isView(body)) { const u = new Uint8Array(body.buffer, body.byteOffset, body.byteLength); let t = ''; for (let i = 0; i < u.length; i++) t += String.fromCharCode(u[i]); return btoa(t); }
    return btoa(String(body));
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
      const bodyB64 = __bodyB64(body);
      netRequestW(JSON.stringify({ method: self._method, url: self._url, headers: self._headers, bodyB64 }), (respJSON) => {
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
      try { b = __bodyB64(d); } catch (e) {}
      netRequestW(JSON.stringify({ method: 'POST', url: String(u), headers: { 'Content-Type': 'text/plain' }, bodyB64: b }), () => {});
      return true;
    };
  } catch (e) {}

  // PointerEvent coalescing — forter coal 扩展对 pointermove 调 getCoalescedEvents
  try {
    if (globalThis.Event && Event.prototype && typeof Event.prototype.getCoalescedEvents !== 'function') {
      Object.defineProperty(Event.prototype, 'getCoalescedEvents', { value: function () { return [this]; }, configurable: true, writable: true });
      Object.defineProperty(Event.prototype, 'getPredictedEvents', { value: function () { return []; }, configurable: true, writable: true });
    }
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
  // __loadFrameDoc — frame realms call this when a remote <iframe src> is set.
  // Fetch the doc, point the frame's location at it, run its scripts. Forter's
  // cdn123 iframe page (events/wpt/token upgrades) depends on this.
  globalThis.__loadFrameDoc = function (url, ref) {
    try { globalThis.__fortLog('frameDoc load ' + String(url).slice(0, 120)); } catch (_) {}
    netRequestW(JSON.stringify({ method: 'GET', url: String(url) }), (r) => {
      try {
        const resp = JSON.parse(r);
        const html = resp.bodyText || '';
        globalThis.__fortLog('frameDoc got ' + resp.status + ' ' + html.length + 'B');
        try {
          const u = new URL(String(url));
          const loc = { href: String(url), origin: u.origin, protocol: u.protocol, host: u.host, hostname: u.hostname, pathname: u.pathname, search: u.search, hash: u.hash || '', port: u.port || '', ancestorOrigins: [] };
          for (const k of Object.keys(loc)) { try { location[k] = loc[k]; } catch (_) { try { Object.defineProperty(location, k, { value: loc[k], configurable: true }); } catch (__) {} } }
          try { document.URL = String(url); } catch (_) {}
          try { document.documentURI = String(url); } catch (_) {}
          try { document.baseURI = String(url); } catch (_) {}
          try { document.domain = u.hostname; } catch (_) {}
          try { Object.defineProperty(document, 'readyState', { value: 'complete', configurable: true }); } catch (_) { try { document.readyState = 'complete'; } catch (_) {} }
        } catch (e) { globalThis.__fortLog('frameDoc loc err ' + e.message); }
        const scripts = [];
        const parseAttrs = (tag) => {
          const attrs = {};
          String(tag).replace(/([\w-]+)\s*=\s*["']([^"']*)["']/g, (m, n, v) => { attrs[n.toLowerCase()] = v; return m; });
          return attrs;
        };
        String(html).replace(/<script\b[^>]*src=["']([^"']+)["'][^>]*>/gi, (m, s) => { scripts.push({ src: s, attrs: parseAttrs(m) }); return m; });
        String(html).replace(/<script\b(?![^>]*src=)([^>]*)>([\s\S]*?)<\/script>/gi, (m, at, code) => { scripts.push({ code, attrs: parseAttrs(at) }); return m; });
        // 把 html 里的普通元素真正挂到 document——enforcement 需要 #app 等节点
        try {
          const VOID = new Set(['meta', 'link', 'br', 'hr', 'img', 'input', 'source', 'wbr', 'col', 'base']);
          const stack = [document.body || document.documentElement];
          String(html)
            .replace(/<!doctype[^>]*>/gi, '')
            .replace(/<script\b[\s\S]*?<\/script>/gi, '')
            .replace(/<(\/?)([a-zA-Z][\w-]*)((?:[^>"']|"[^"]*"|'[^']*')*?)(\/?)>/g, (m, close, tag, attrs) => {
              tag = tag.toLowerCase();
              if (tag === 'html' || tag === 'head' || tag === 'body') {
                const el = tag === 'body' ? document.body : tag === 'head' ? document.head : document.documentElement;
                if (el) stack.push(el);
                return m;
              }
              if (close) {
                for (let i = stack.length - 1; i > 0; i--) {
                  if (stack[i].tagName === tag.toUpperCase()) { stack.length = i; break; }
                }
                return m;
              }
              let el;
              try { el = document.createElement(tag); } catch (_) { return m; }
              String(attrs || '').replace(/([\w-]+)\s*=\s*["']([^"']*)["']/g, (mm, n, v) => {
                try { el.setAttribute(n, v); } catch (_) { try { el[n] = v; } catch (__) {} }
                return mm;
              });
              try { (stack[stack.length - 1] || document.body).appendChild(el); } catch (_) {}
              if (!VOID.has(tag)) stack.push(el);
              return m;
            });
          try { globalThis.__fortLog('frameDom built: app=' + !!document.getElementById('app')); } catch (_) {}
        } catch (_) {}
        const mountScriptEl = (s) => {
          // 真实节点:enforcement.js 通过 getElementById('enforcementScript')
          // / document.currentScript 读 data-* 配置
          try {
            const el = document.createElement('script');
            for (const [k, v] of Object.entries(s.attrs || {})) {
              try { el.setAttribute(k, v); } catch (_) {}
            }
            (document.head || document.body || document.documentElement).appendChild(el);
            try { Object.defineProperty(document, 'currentScript', { value: el, configurable: true }); } catch (_) { try { document.currentScript = el; } catch (_) {} }
            return el;
          } catch (e) { return null; }
        };
        const run = (i) => {
          if (i >= scripts.length) {
            try {
              const ev = document.createEvent ? document.createEvent('Event') : { type: 'load' };
              ev.initEvent && ev.initEvent('DOMContentLoaded', false, false);
              document.dispatchEvent && document.dispatchEvent(ev);
            } catch (_) {}
            // enforcement 框架可能等 window.load 才 init
            try {
              const lv = document.createEvent ? document.createEvent('Event') : { type: 'load' };
              lv.initEvent && lv.initEvent('load', false, false);
              (window.dispatchEvent || globalThis.dispatchEvent).call(typeof window !== 'undefined' ? window : globalThis, lv);
            } catch (_) {}
            // frame 就绪 → 通知父 realm 触发 iframe.onload(api.js 靠它握手)
            try {
              let dbg = '';
              try { dbg += 'scripts=' + document.getElementsByTagName('script').length + ' '; } catch (e) { dbg += 'gbt ERR:' + e.message + ' '; }
              try { const s2 = document.createElement('script'); s2.id = 'x'; s2.type = 'text/javascript'; s2.async = true; s2.onerror = function () {}; dbg += 'allok '; } catch (e) { dbg += 'set ERR:' + e.message + ' '; }
              try { const s3 = document.createElement('script'); s3.src = 'https://x.y/z.js'; dbg += 'src=' + String(s3.src).slice(0, 30); } catch (e) { dbg += 'src ERR:' + e.message; }
              globalThis.__fortLog('frameDbg2 ' + dbg);
            } catch (_) {}
            try { if (ref && globalThis.__fireFrameLoad) globalThis.__fireFrameLoad(ref); } catch (_) {}
            return;
          }
          const s = scripts[i];
          if (s.code && s.code.trim()) {
            globalThis.__fortLog('frameDoc inline ' + s.code.length + 'B');
            mountScriptEl(s);
            try { eval(s.code); } catch (e) { globalThis.__fortLog('frameDoc eval err ' + String(e.stack || e).slice(0, 300)); }
            run(i + 1);
          } else if (s.src) {
            const abs = /^https?:/i.test(s.src) ? s.src : new URL(s.src, String(url)).href;
            globalThis.__fortLog('frameDoc ext ' + abs.slice(0, 120));
            netRequestW(JSON.stringify({ method: 'GET', url: abs }), (r2) => {
              try {
                const txt = JSON.parse(r2).bodyText || '';
                globalThis.__fortLog('frameDoc ext got ' + txt.length + 'B');
                mountScriptEl(s);
                try {
                  const patched = txt
                    .replace("if(!kt.id||c.id!==kt.id)return;", "if(!kt.id||c.id!==kt.id){globalThis.__fortLog('Bt drop k.id='+kt.id+' c.id='+(c&&c.id));return;}globalThis.__fortLog('Bt ok msg='+c.message);")
                    .replace('Et("iframe_loaded",{})', 'globalThis.__fortLog("frame boot Et");Et("iframe_loaded",{})')
                    .replace('(o=document.createElement("script")).id="fc-script"', 'globalThis.__fortLog("fc-script inject");(o=function(){try{var __s=document.createElement("script");globalThis.__fortLog("ce ok "+typeof __s);return __s}catch(__x){globalThis.__fortLog("ce ERR:"+String(__x&&__x.stack||__x).slice(0,200));throw __x}}()).id="fc-script"')
                    .replace('o.type="text/javascript"', 'o.type="text/javascript",globalThis.__fortLog("t.type ok")')
                    .replace('o.async=!0', 'o.async=(globalThis.__fortLog("t.async ok"),!0)')
                    .replace('o.src=Z(e)', 'o.src=function(){try{var __v=Z(e);globalThis.__fortLog("fc-script src="+String(__v).slice(0,150));return __v}catch(ex){globalThis.__fortLog("Z err:"+String(ex&&ex.stack||ex).slice(0,200));throw ex}}()')
                    .replace('t.n=1,J(e);case 1:', 't.n=1,function(){try{var __p=J(e);globalThis.__fortLog("J called p="+typeof __p);return __p}catch(x){globalThis.__fortLog("J err:"+String(x&&x.stack||x).slice(0,250));throw x}}();case 1:')
                    .replace('o.onerror=function(){r(o.src)}', 'o.onerror=function(){globalThis.__fortLog("fc-script onerror src="+String(o.src).slice(0,100));r(o.src)}')
                    .replace('(a=document.getElementsByTagName("script")[0]).parentNode.insertBefore(o,a)', '(a=document.getElementsByTagName("script")[0])?(a.parentNode.insertBefore(o,a),globalThis.__fortLog("fc-script inserted")):globalThis.__fortLog("fc-script no-script0")');
                  if (patched === txt) globalThis.__fortLog('Bt patch no-match');
                  eval(patched);
                } catch (e) { globalThis.__fortLog('frameDoc ext eval err ' + String(e.stack || e).slice(0, 300)); }
              } catch (e) {}
              run(i + 1);
            });
          } else run(i + 1);
        };
        run(0);
      } catch (e) { globalThis.__fortLog('frameDoc err ' + String(e.stack || e).slice(0, 300)); }
    });
  };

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
            netRequestW(JSON.stringify({ method: 'GET', url: String(s.src) }), (r) => {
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
        set(v) { _sd = String(v); globalThis.__fortLog('iframe srcdoc set ' + _sd.length + 'B [' + _sd.slice(0, 400).replace(/\s+/g, ' ') + ']'); runFrameScripts(el, _sd); },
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
                try { fw.__loadFrameDoc(_fsrc, el.__ref); } catch (e) { log('frameDoc err ' + e.message); }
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
        if (kk === 'srcdoc') { globalThis.__fortLog('iframe srcdoc attr ' + String(v).length + 'B [' + String(v).slice(0, 400).replace(/\s+/g, ' ') + ']'); runFrameScripts(el, v); }
        if (kk === 'src' && /^https?:/i.test(String(v))) {
          globalThis.__fortLog('iframe src attr ' + String(v).slice(0, 100));
          const u = String(v);
          const t = setInterval(() => {
            const fw = el.contentWindow;
            if (fw && fw.__loadFrameDoc) { clearInterval(t); try { fw.__loadFrameDoc(u, el.__ref); } catch (e) {} }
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
        cd.write = function (h) { globalThis.__fortLog('iframe doc.write ' + String(h).length + 'B [' + String(h).slice(0, 300).replace(/\s+/g, ' ') + ']'); runFrameScripts(el, h); if (_w) try { _w(h); } catch (_) {} };
        if (cd.open) cd.open = function () { return cd; };
      } catch (e) {}
    }, 0);
  }
  try {
    let _ftrI;
    Object.defineProperty(window, 'FtrIframe', {
      get() { return _ftrI; },
      set(v) { _ftrI = v; globalThis.__fortLog('window.FtrIframe SET ' + (v ? 'obj' : String(v))); },
      configurable: true,
    });
    // getElementById probe — forter looks up its iframe by id
    const _gebi = document.getElementById && document.getElementById.bind(document);
    if (_gebi) document.getElementById = function (id) { const r = _gebi(id); globalThis.__fortLog('getElementById ' + id + ' -> ' + (r ? 'found' : 'null')); return r; };
  } catch (e) {}
  // synthetic user activity — forter's events buffer only fills when real
  // input events fire; a zero-input session posts nothing and the token never
  // upgrades past the degraded grade.
  try {
    let __mx = 800, __my = 500, __step = 0;
    const __fireUI = (type, opts) => {
      const targets = [document, window, document.body];
      // forter attaches listeners inside its hidden same-origin iframes —
      // synthetic events must land on each frame's window/document too
      try {
        for (const f of (globalThis.__iframes || [])) {
          try { if (f.contentWindow) targets.push(f.contentWindow); } catch (_) {}
          try { if (f.contentDocument) targets.push(f.contentDocument, f.contentDocument.body); } catch (_) {}
        }
      } catch (_) {}
      for (const target of targets) {
        try {
          const ev = new Event(type, { bubbles: true, cancelable: true });
          for (const k of Object.keys(opts || {})) { try { ev[k] = opts[k]; } catch (_) { try { Object.defineProperty(ev, k, { value: opts[k] }); } catch (__) {} } }
          target && target.dispatchEvent && target.dispatchEvent(ev);
        } catch (_) {}
      }
    };
    const __tick = () => {
      try {
        __step++;
        __mx += (Math.random() * 60 - 30) | 0; __my += (Math.random() * 50 - 25) | 0;
        __mx = Math.max(0, Math.min(2560, __mx)); __my = Math.max(0, Math.min(1400, __my));
        __fireUI('mousemove', { clientX: __mx, clientY: __my, screenX: __mx, screenY: __my, pageX: __mx, pageY: __my, movementX: (Math.random() * 20 - 10) | 0, movementY: (Math.random() * 20 - 10) | 0, buttons: 0 });
        __fireUI('pointermove', { clientX: __mx, clientY: __my, pointerType: 'mouse', isPrimary: true });
        if (__step % 9 === 0) { __fireUI('mousedown', { clientX: __mx, clientY: __my, button: 0, buttons: 1 }); __fireUI('mouseup', { clientX: __mx, clientY: __my, button: 0, buttons: 0 }); __fireUI('click', { clientX: __mx, clientY: __my, button: 0 }); }
        if (__step % 7 === 0) __fireUI('wheel', { clientX: __mx, clientY: __my, deltaY: 120, deltaMode: 0 });
        if (__step % 11 === 0) __fireUI('scroll', {});
        if (__step % 13 === 0) __fireUI('keydown', { key: 'a', code: 'KeyA', keyCode: 65, which: 65 }) || __fireUI('keyup', { key: 'a', code: 'KeyA', keyCode: 65, which: 65 });
        if (__step % 5 === 0) __fireUI('focus', {}) || __fireUI('blur', {});
      } catch (_) {}
      setTimeout(__tick, 700 + Math.random() * 900);
    };
    setTimeout(__tick, 800);
    // forter flushes its event buffer on page lifecycle transitions — fire
    // visibilitychange/pagehide/beforeunload repeatedly so cdn3/events posts
    const __flush = () => {
      for (const t of ['visibilitychange', 'pagehide', 'beforeunload', 'blur', 'focusout', 'freeze']) {
        try { __fireUI(t, {}); } catch (_) {}
      }
      setTimeout(__flush, 8000);
    };
    setTimeout(__flush, 12000);
    // forter also reads document.hasFocus / visibilityState
    try { Object.defineProperty(document, 'visibilityState', { get: () => 'visible', configurable: true }); } catch (_) {}
    try { Object.defineProperty(document, 'hasFocus', { value: () => true, configurable: true }); } catch (_) { try { document.hasFocus = () => true; } catch (__) {} }
  } catch (e) {}

  try {
    const _g = localStorage.getItem.bind(localStorage), _s = localStorage.setItem.bind(localStorage);
    localStorage.getItem = function (k) { const v = _g(k); if (/ftr|pow/i.test(String(k))) try { globalThis.__fortLog('ls.get ' + k + '=' + String(v).slice(0, 80)); } catch (_) {} return v; };
    localStorage.setItem = function (k, v) { if (/ftr|pow/i.test(String(k))) try { globalThis.__fortLog('ls.set ' + k + '=' + String(v).slice(0, 80)); } catch (_) {} return _s(k, v); };
  } catch (e) {}
  const _ce = document.createElement.bind(document);
  document.createElement = function (tag) {
    const el = _ce(tag);
    const t = String(tag).toLowerCase();
    if (t === 'script') watchScript(el);
    if (t === 'iframe') {
      watchIframe(el);
      try { (globalThis.__iframes = globalThis.__iframes || []).push(el); } catch (_) {}
      try { globalThis.__fortLog('iframe created ' + String(new Error().stack || '').split('\n').slice(1, 4).join(' < ').slice(0, 200)); } catch (_) {}
      try {
        const _gcw = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), 'contentWindow') || Object.getOwnPropertyDescriptor(el, 'contentWindow');
        const _cwGet = _gcw && _gcw.get;
        Object.defineProperty(el, 'contentWindow', {
          get() { const v = _cwGet ? _cwGet.call(this) : undefined; globalThis.__fortLog('iframe contentWindow get ' + (v ? 'ok' : 'null')); return v; },
          set(v) { globalThis.__fortLog('iframe contentWindow set'); },
          configurable: true,
        });
      } catch (e) { globalThis.__fortLog('cw wrap err ' + e.message); }
    }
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
    __setG('Blob', class {
      constructor(parts, opts) {
        const toU8 = (x) => {
          if (x == null) return new Uint8Array(0);
          if (typeof x === 'string') return new TextEncoder().encode(x);
          if (x instanceof Uint8Array) return x;
          if (x instanceof ArrayBuffer) return new Uint8Array(x);
          if (typeof ArrayBuffer.isView === 'function' && ArrayBuffer.isView(x)) return new Uint8Array(x.buffer, x.byteOffset || 0, x.byteLength);
          if (typeof x.__bytes === 'function') return x.__bytes();
          return new TextEncoder().encode(String(x));
        };
        this.__chunks = (parts || []).map(toU8);
        this.size = this.__chunks.reduce((a, c) => a + c.length, 0);
        this.type = (opts && opts.type) || '';
      }
      __bytes() {
        const u = new Uint8Array(this.size); let o = 0;
        for (const c of this.__chunks) { u.set(c, o); o += c.length; }
        return u;
      }
      __text() { return new TextDecoder().decode(this.__bytes()); }
      get __parts() { return [this.__text()]; }
      arrayBuffer() { const u = this.__bytes(); return Promise.resolve(u.buffer); }
      text() { return Promise.resolve(this.__text()); }
      slice(a, b, t) { return new Blob([this.__bytes().slice(a == null ? 0 : a, b)], { type: t }); }
      stream() { return new (globalThis.ReadableStream || function () {})([this.__bytes()]); }
    });
    URL.createObjectURL = (b) => {
      const u = 'blob:' + location.origin + '/' + Math.random().toString(16).slice(2);
      globalThis.__blobStore.set(u, (b && b.__parts || []).join(''));
      return u;
    };
    URL.revokeObjectURL = (u) => { globalThis.__blobStore.delete(u); };
    // Web Streams subset — forter's gzip+enc event body path needs
    // CompressionStream('gzip') + Blob.stream().pipeThrough().getReader()
    class _Reader {
      constructor(chunks) { this._q = chunks.slice(); }
      read() { const it = this._q.length ? { value: this._q.shift(), done: false } : { value: undefined, done: true }; try { globalThis.__fortLog && globalThis.__fortLog('ftrRead done=' + it.done); } catch (_) {} return Promise.resolve(it); }
      releaseLock() {}
    }
    class _RS {
      constructor(chunks) { this._chunks = chunks || []; }
      getReader() { return new _Reader(this._chunks); }
      pipeThrough(cs) { return new _RS(cs._xform(this._chunks)); }
    }
    __setG('ReadableStream', _RS);
    __setG('CompressionStream', class {
      constructor(fmt) { this._fmt = fmt || 'gzip'; this._t = new TransformStream(); }
      _xform(chunks) {
        const bytes = [];
        for (const c of chunks) {
          const u8 = c instanceof Uint8Array ? c : new Uint8Array(c instanceof ArrayBuffer ? c : new TextEncoder().encode(typeof c === 'string' ? c : String(c)));
          for (let i = 0; i < u8.length; i++) bytes.push(u8[i]);
        }
        let b64 = '';
        for (let i = 0; i < bytes.length; i++) b64 += String.fromCharCode(bytes[i]);
        try { globalThis.__fortLog && globalThis.__fortLog('ftrGzip in=' + bytes.length + ' gzfn=' + typeof globalThis.__gzip); } catch (_) {}
        let r = null;
        try { r = globalThis.__gzip(btoa(b64)) || {}; } catch (e9x) { try { globalThis.__fortLog && globalThis.__fortLog('ftrGzip THROW ' + String(e9x && e9x.message || e9x).slice(0, 120)); } catch (_) {} }
        try { globalThis.__fortLog && globalThis.__fortLog('ftrGzip out=' + (r && r.b64 ? r.b64.length : -1) + (r && r.error ? ' err=' + r.error : '')); } catch (_) {}
        if (r && r.b64) {
          const bin = atob(r.b64), out = new Uint8Array(bin.length);
          for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
          return [out];
        }
        return [];
      }
    });
    __setG('TransformStream', class { constructor() { this.readable = {}; this.writable = {}; } });
    try { __setG('DecompressionStream', globalThis.CompressionStream); } catch (_) {}
    // Blob.stream — forter pipes the event JSON through CompressionStream
    try {
      const _B = globalThis.Blob;
      _B.prototype.stream = function () {
        return new _RS([this.__bytes()]);
      };
    } catch (e) {}
  } catch (e) {}
  try { Object.defineProperty(Notification, 'permission', { get: () => 'default' }); } catch (e) {
    try { Notification.permission = 'default'; } catch (_) {}
  }
  try {
    __setG('Worker', class VMWorker {
      constructor(src) {
        const listeners = { message: [], error: [] };
        const self = this;
        this._l = listeners;
        const start = (code) => {
          globalThis.__fortLog('new Worker src=' + String(src).slice(0, 80) + ' srclen=' + code.length);
          if (code.length < 3000) globalThis.__fortLog('WORKER-SRC ' + code);
          this._wctx = globalThis.__spawnWorker(code, {
            postMessage(msg) {
              try { globalThis.__fortLog('worker->parent ' + (typeof msg === 'string' ? msg : JSON.stringify(msg)).slice(0, 200)); } catch (_) {}
              // pow solved upstream but forter never lands ftr_pow in the
              // cookie — stash <c>-<sol>-v2; Go cookieSet publishes it
              try {
                if (msg && msg.type === 'TOKEN' && msg.c && msg.solution != null) {
                  globalThis.__powVal = String(msg.c) + '-' + String(msg.solution) + '-v2';
                  globalThis.__fortLog('pow stashed ' + globalThis.__powVal);
                }
                // forter's own re-challenge scheduler is throttled/broken here —
                // drive the multi-round loop natively: refetch cdn123 challenge
                // and feed the same worker until the server stops issuing.
                if (msg && msg.type === 'CHALLENGE_REQUEST') {
                  globalThis.__fortLog('challenge_req powWorker=' + (self.__powWorker === self) + ' dev=' + String(globalThis.__powDev || ''));
                }
                if (msg && msg.type === 'CHALLENGE_REQUEST' && self.__powWorker === self) {
                  setTimeout(() => {
                    try {
                      const dev = String(globalThis.__powDev || '');
                      netRequestW(JSON.stringify({ method: 'GET', url: 'https://cdn123.forter.com?u=' + dev + '&v=2' }), (r) => {
                        try {
                          const j = JSON.parse(JSON.parse(r).bodyText || '{}');
                          globalThis.__fortLog('pow next c=' + String(j.c || '').slice(0, 20) + ' d=' + j.d);
                          self.postMessage({ c: j.c, tz: j.d, startTime: Date.now(), exp: 200 });
                        } catch (e) {}
                      });
                    } catch (e) {}
                  }, 250);
                }
              } catch (_) {}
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
          netRequestW(JSON.stringify({ method: 'GET', url: String(src) }), (r) => {
            try { start(JSON.parse(r).bodyText || ''); } catch (e) { globalThis.__fortLog('worker fetch err ' + e.message); }
          });
        } else start(cached);
      }
      postMessage(msg) {
        const wctx = this._wctx;
        try {
          if (msg && msg.c && msg.exp && msg.startTime) {
            this.__powWorker = this;
            const m = (document.cookie.match(/forterToken=([^;]+)/) || [])[1];
            if (m) globalThis.__powDev = decodeURIComponent(m).split('_')[0];
          }
        } catch (_) {}
        try { globalThis.__fortLog('parent->worker ' + (typeof msg === 'string' ? msg : JSON.stringify(msg)).slice(0, 200) + ' handler=' + !!(wctx && (wctx.onmessage || (wctx.self && wctx.self.onmessage)))); } catch (_) {}
        setTimeout(() => {
          try {
            if (wctx && typeof wctx.__fireWorkerMsg === 'function') { wctx.__fireWorkerMsg(msg); return; }
            const h = wctx && (wctx.onmessage || (wctx.self && wctx.self.onmessage));
            if (h) h({ data: msg });
          } catch (e) { globalThis.__fortLog('worker handler err ' + String(e.stack || e).slice(0, 300)); }
        }, 0);
      }
      terminate() {}
      addEventListener(t, f) { (this._l[t] = this._l[t] || []).push(f); }
      removeEventListener() {}
      dispatchEvent() { return true; }
    });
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
    {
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
      globalThis.mozRTCPeerConnection = VMRTCPC;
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
    if (true) {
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
      const __idbImpl = {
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
      try { Object.defineProperty(globalThis, 'indexedDB', { value: __idbImpl, configurable: true, writable: true, enumerable: true }); } catch (e) { try { globalThis.indexedDB = __idbImpl; } catch (_) {} }
      try { if (window !== globalThis) Object.defineProperty(window, 'indexedDB', { value: __idbImpl, configurable: true, writable: true, enumerable: true }); } catch (e) {}
    }
    if (!globalThis.openDatabase) globalThis.openDatabase = function () { return { transaction(cb) { try { cb && cb({ executeSql(sql, args, ok) { try { ok && ok(null, { rows: { length: 0, item: () => null } }); } catch (e) {} } }); } catch (e) {} }, readTransaction(cb) { this.transaction(cb); } }; };
    if (!globalThis.DOMException) globalThis.DOMException = class DOMException extends Error { constructor(msg, name) { super(msg); this.name = name || 'Error'; } };
  } catch (e) {}

  // ── 跨 realm message 丢包修补 ─────────────────────────────
  // dom 的 attached() 在 iframe 挂上就发 load 事件 —— api.js 的 onload
  // 握手 postMessage 打进还没装 listener 的 frame,静默丢弃。
  // 缓存无 listener 时到达的 message,第一个 message listener
  // 注册时重放,enforcement 握手才能跑起来。
  try {
    if (!globalThis.__noMsgWrap) {
    let __msgListeners = 0;
    const __msgQueue = [];
    const _addEL = globalThis.addEventListener;
    if (typeof _addEL === 'function') {
      globalThis.addEventListener = function (type, cb, opt) {
        if (String(type) === 'message' && typeof cb === 'function') {
          __msgListeners++;
          const r = _addEL.call(this, type, cb, opt);
          // 补发积压的握手消息
          while (__msgQueue.length) {
            const ev = __msgQueue.shift();
            try { globalThis.__fortLog('msg replay @' + String(location.href).slice(0, 80) + ' q=' + __msgQueue.length); } catch (_) {}
            try { cb.call(this, ev); } catch (e) { try { globalThis.__fortLog('msg replay err ' + e.message); } catch (_) {} }
          }
          return r;
        }
        return _addEL.call(this, type, cb, opt);
      };
    }
    // window/document 上的 listener 也要计数
    try {
      for (const host of [typeof window !== 'undefined' && window !== globalThis ? window : null, typeof document !== 'undefined' ? document : null]) {
        if (!host || typeof host.addEventListener !== 'function') continue;
        const _had = host.addEventListener.bind(host);
        host.addEventListener = function (type, cb, opt) {
          if (String(type) === 'message' && typeof cb === 'function') {
            __msgListeners++;
            const r = _had(type, cb, opt);
            while (__msgQueue.length) { const ev = __msgQueue.shift(); try { cb.call(this === document ? window : this, ev); } catch (e) {} }
            return r;
          }
          return _had(type, cb, opt);
        };
      }
    } catch (e) {}
    const _de = globalThis.dispatchEvent || (typeof window !== 'undefined' && window.dispatchEvent);
    const wrap = function (ev) {
      if (ev && String(ev.type) === 'message') {
        if (__msgListeners === 0) {
          __msgQueue.push(ev);
          try { globalThis.__fortLog('msg queued (no listener) q=' + __msgQueue.length + ' @' + String(location.href).slice(0, 80)); } catch (_) {}
          return true;
        }
        try { globalThis.__fortLog('msg deliver @' + String(location.href).slice(0, 80) + ' data=' + String(typeof ev.data === 'string' ? ev.data : JSON.stringify(ev.data)).slice(0, 120)); } catch (_) {}
      }
      return _de ? _de.call(this === globalThis ? globalThis : this, ev) : true;
    };
    try { globalThis.dispatchEvent = wrap; } catch (e) {}
    try { if (typeof window !== 'undefined' && window !== globalThis) window.dispatchEvent = wrap; } catch (e) {}
    // onmessage 赋值通道 —— enforcement 可能不走 addEventListener
    try {
      let _onm = null;
      Object.defineProperty(globalThis, 'onmessage', {
        get() { return _onm; },
        set(cb) {
          _onm = cb;
          if (typeof cb === 'function') {
            __msgListeners++;
            while (__msgQueue.length) { const ev = __msgQueue.shift(); try { cb.call(this, ev); } catch (e) {} }
          }
        },
        configurable: true,
      });
    } catch (e) {}
    }
  } catch (e) {}

  // ── 缺失 Web API polyfill(enforcement iframe 的硬依赖)───────
  try {
    if (!globalThis.__noPoly) {
    // URLSearchParams — dom 方法表已补,仅在全局缺失时兜底
    if (typeof globalThis.URLSearchParams !== 'function')
    globalThis.URLSearchParams = class URLSearchParams {
      constructor(init) {
        this._pairs = [];
        if (init == null || init === '') return;
        if (typeof init === 'string') {
          const s = init.startsWith('?') ? init.slice(1) : init;
          for (const part of s.split('&')) {
            if (!part) continue;
            const eq = part.indexOf('=');
            const k = eq < 0 ? part : part.slice(0, eq);
            const v = eq < 0 ? '' : part.slice(eq + 1);
            this._pairs.push([this._d(k), this._d(v)]);
          }
        } else if (Array.isArray(init) || (init && init[Symbol.iterator] && !(init instanceof Map))) {
          for (const p of init) { const a = [...p]; this._pairs.push([String(a[0]), String(a[1])]); }
        } else if (init instanceof Map) {
          init.forEach((v, k) => this._pairs.push([String(k), String(v)]));
        } else if (typeof init === 'object') {
          for (const k of Object.keys(init)) this._pairs.push([String(k), String(init[k])]);
        }
      }
      _d(s) { try { return decodeURIComponent(String(s).replace(/\+/g, ' ')); } catch (e) { return String(s); } }
      _e(s) { return encodeURIComponent(String(s)).replace(/%20/g, '+'); }
      get size() { return this._pairs.length; }
      append(k, v) { this._pairs.push([String(k), String(v)]); }
      delete(k, v) { this._pairs = v === undefined ? this._pairs.filter(p => p[0] !== String(k)) : this._pairs.filter(p => !(p[0] === String(k) && p[1] === String(v))); }
      get(k) { const p = this._pairs.find(p => p[0] === String(k)); return p ? p[1] : null; }
      getAll(k) { return this._pairs.filter(p => p[0] === String(k)).map(p => p[1]); }
      has(k, v) { return v === undefined ? this._pairs.some(p => p[0] === String(k)) : this._pairs.some(p => p[0] === String(k) && p[1] === String(v)); }
      set(k, v) { this.delete(k); this.append(k, v); }
      sort() { this._pairs.sort((a, b) => a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0); }
      forEach(cb, thisArg) { for (const [k, v] of this._pairs) cb.call(thisArg, v, k, this); }
      keys() { return this._pairs.map(p => p[0])[Symbol.iterator](); }
      values() { return this._pairs.map(p => p[1])[Symbol.iterator](); }
      entries() { return this._pairs.map(p => p.slice())[Symbol.iterator](); }
      [Symbol.iterator]() { return this.entries(); }
      toString() { return this._pairs.map(([k, v]) => this._e(k) + '=' + this._e(v)).join('&'); }
    };
    // DOMTokenList — classList 走元素 class 属性(仅在 proto 可写时补)
    if (!globalThis.__noPoly2) {
    const _tok = (el) => {
      const list = () => String((el.getAttribute && el.getAttribute('class')) || '').split(/\s+/).filter(Boolean);
      const sync = (l) => { try { el.setAttribute('class', l.join(' ')); } catch (e) {} };
      return {
        get length() { return list().length; },
        item: i => list()[i] || null,
        contains: c => list().includes(String(c)),
        add: function () { const l = list(); for (const c of arguments) { c = String(c); if (c && !l.includes(c)) l.push(c); } sync(l); },
        remove: function () { let l = list(); for (const c of arguments) l = l.filter(x => x !== String(c)); sync(l); },
        toggle: function (c, force) { const l = list(); c = String(c); if (force === true || (force === undefined && !l.includes(c))) { if (!l.includes(c)) l.push(c); sync(l); return true; } sync(l.filter(x => x !== c)); return false; },
        replace: (o, n) => { const l = list().map(x => x === String(o) ? String(n) : x); sync(l); },
        get value() { return list().join(' '); },
        [Symbol.iterator]: function* () { yield* list(); },
      };
    };
    // shape 自带的 DOMTokenList 也可能是只读/缺方法——在原型上补齐
    try {
      const TP = globalThis.DOMTokenList && globalThis.DOMTokenList.prototype;
      if (TP) {
        for (const [k, v] of Object.entries({
          add() { const l = (this.value || '').split(/\s+/).filter(Boolean); for (const c of arguments) { c = String(c); if (c && !l.includes(c)) l.push(c); } try { this.value = l.join(' '); } catch (_) {} },
          remove() { const l = (this.value || '').split(/\s+/).filter(Boolean).filter(x => ![...arguments].map(String).includes(x)); try { this.value = l.join(' '); } catch (_) {} },
          contains(c) { return (this.value || '').split(/\s+/).includes(String(c)); },
          toggle(c, f) { const l = (this.value || '').split(/\s+/).filter(Boolean); c = String(c); const has = l.includes(c); const want = f === undefined ? !has : !!f; try { this.value = want ? [...l, ...(has ? [] : [c])].join(' ') : l.filter(x => x !== c).join(' '); } catch (_) {} return want; },
        })) {
          try { Object.defineProperty(TP, k, { value: v, writable: true, configurable: true }); } catch (_) { try { TP[k] = v; } catch (__) {} }
        }
      }
    } catch (e) {}
    for (const proto of [globalThis.HTMLElement && globalThis.HTMLElement.prototype, globalThis.Element && globalThis.Element.prototype]) {
      if (!proto) continue;
      try {
        const d = Object.getOwnPropertyDescriptor(proto, 'classList');
        if (d && d.get && !d.set && d.configurable === false) continue; // dom 原生只读版,别动
        if (d && d.get) continue; // 已有实现
        Object.defineProperty(proto, 'classList', { get() { return _tok(this); }, set(v) { try { this.setAttribute('class', String(v)); } catch (e) {} }, configurable: true, writable: true });
      } catch (e) {}
    }
    // insertAdjacentElement/insertAdjacentHTML — enforcement 往里塞子节点
    if (!globalThis.__noPoly3) {
    try {
      const EP = globalThis.Element && globalThis.Element.prototype;
      if (EP) {
        EP.insertAdjacentElement = function (pos, el) {
          const t = String(pos).toLowerCase();
          try {
            if (t === 'beforeend') return this.appendChild(el);
            if (t === 'afterbegin') return this.insertBefore(el, this.firstChild || null);
            if (t === 'beforebegin' && this.parentNode) return this.parentNode.insertBefore(el, this);
            if (t === 'afterend' && this.parentNode) return this.parentNode.insertBefore(el, this.nextSibling || null);
          } catch (e) {}
          return el;
        };
        EP.insertAdjacentText = function (pos, text) {
          try {
            const tn = (this.ownerDocument || document).createTextNode(String(text));
            return this.insertAdjacentElement(pos, tn);
          } catch (e) {}
        };
        EP.insertAdjacentHTML = function (pos, html) {
          // 简易:textContent 包装 —— enforcement 只用它塞 <div>/<input> 占位
          try {
            const w = document.createElement('div');
            w.innerHTML = String(html);
            const kids = (w.childNodes && w.childNodes.length ? [...w.childNodes] : []) ;
            for (const k of kids) this.insertAdjacentElement(pos, k);
          } catch (e) {}
        };
      }
    } catch (e) {}
    }
    // navigation — dom 方法表已覆盖(Navigation.entries/navigate);fp 探测
    // 会试探赋值,只补缺失且保持可写
    try {
      const nav = globalThis.navigation;
      if (nav && !nav.currentEntry) { try { nav.currentEntry = { url: String(location.href), key: 'k0', id: 'i0', index: 0, sameDocument: true }; } catch (e) {} }
    } catch (e) {}
    }
    }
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

// dom.js 按 Firefox 形状表为一个 Realm 生成 Window、WebIDL 接口对象与实例
(function installDOM(shape, profile, host) {
  'use strict';
  const g = globalThis;
  const markNative = host.markNative;
  const native = (fn, name, sourceName) => {
    Object.defineProperty(fn, 'name', { configurable: true, value: name });
    markNative(fn, 'function ' + sourceName + '() {\n    [native code]\n}');
    return fn;
  };
  const nativeFunction = (name, fn) => native(fn, name, name);
  const hostGlobals = host.globals || {};
  const getters = {};
  const setters = {};
  const methods = {};
  const constructors = {};
  const brands = host.brands;
  const realmName = host.realm;
  const topRealm = host.topRealm || null;
  const ES = new Set(['Object', 'Function', 'Array', 'Boolean', 'Date', 'Number', 'String', 'RegExp', 'Error', 'InternalError', 'AggregateError', 'EvalError', 'RangeError', 'ReferenceError', 'SuppressedError', 'SyntaxError', 'TypeError', 'URIError', 'ArrayBuffer', 'SharedArrayBuffer', 'Int8Array', 'Uint8Array', 'Int16Array', 'Uint16Array', 'Int32Array', 'Uint32Array', 'Float32Array', 'Float64Array', 'Uint8ClampedArray', 'BigInt64Array', 'BigUint64Array', 'Float16Array', 'BigInt', 'Map', 'Set', 'WeakMap', 'WeakSet', 'DataView', 'Symbol', 'Promise', 'Proxy', 'FinalizationRegistry', 'WeakRef', 'Iterator', 'DisposableStack', 'AsyncDisposableStack']);
  const infos = Object.create(null);
  const protos = Object.create(null);
  const ctors = Object.create(null);
  const parentOf = Object.create(null);
  const singletons = Object.create(null);
  const getterCache = new Map();
  const promiseMembers = new Set(shape.promises || []);
  const pending = () => new Promise(() => {});
  const define = Object.defineProperty;
  const keyOf = name => name.startsWith('@@') ? Symbol[name.slice(2)] : name;
  const has = (flags, flag) => flags.indexOf(flag) >= 0;
  const setLength = (fn, length) => define(fn, 'length', { configurable: true, value: length });
  const errorClass = text => {
    const match = /^(\w+): ([\s\S]*)$/.exec(text || '');
    const type = match && typeof g[match[1]] === 'function' ? g[match[1]] : TypeError;
    return [type, match ? match[2] : text];
  };
  const throwCaptured = text => {
    const [type, message] = errorClass(text);
    if (type === g.DOMException || (match => match && /Error$/.test(match[1]) && typeof g[match[1]] !== 'function')(/^(\w+): /.exec(text))) {
      const name = /^(\w+): /.exec(text)[1];
      throw new g.DOMException(message, name);
    }
    throw new type(message);
  };
  const isA = (iface, target) => {
    for (let current = iface; current; current = parentOf[current]) if (current === target) return true;
    return false;
  };
  const brandCheck = (self, iface) => {
    if ((self === undefined || self === null) && iface === 'Window') self = g;
    const brand = self !== null && (typeof self === 'object' || typeof self === 'function') ? brands.get(self) : undefined;
    return brand && isA(brand.iface, iface) ? brand : null;
  };
  const brandError = (iface, member) => {
    const error = new TypeError("'" + member + "' called on an object that does not implement interface " + iface + '.');
    try { if (typeof host.debugBrandError === 'function') host.debugBrandError(iface, member); } catch (_) {}
    return error;
  };
  const brandOf = (self, iface, member) => {
    const brand = brandCheck(self, iface);
    if (!brand) {
      try { if (typeof host.debugBrandSelf === 'function') host.debugBrandSelf(iface, member, self, brands.get(self)); } catch (_) {}
      throw brandError(iface, member);
    }
    return brand;
  };
  const realmOfPath = path => {
    if (path.startsWith('top.') && topRealm) return [topRealm, path.slice(4)];
    return [api, path.replace(/^(frame|top)\./, '')];
  };
  const resolveRef = path => {
    const [target, key] = realmOfPath(path);
    return target.singleton(key);
  };
  const decode = encoded => {
    switch (encoded.t) {
      case 'u': return undefined;
      case 'null': return null;
      case 's': case 'b': return encoded.v;
      case 'n': return typeof encoded.v === 'string' ? Number(encoded.v) : encoded.v;
      case 'bigint': return BigInt(encoded.v);
      case 'sym': return Symbol(encoded.v);
      case 'a': return encoded.v.map(decode);
      case 'ref': return resolveRef(encoded.v);
      case 'f': return nativeFunction(encoded.v, function () {});
      case 'o': return infos[encoded.k] || infos[encoded.c] ? create(infos[encoded.k] ? encoded.k : encoded.c) : plainObject(encoded.c);
      case 'throw': return throwCaptured(encoded.v);
      default: return undefined;
    }
  };
  const plainObject = tag => {
    const object = {};
    if (tag && tag !== 'Object') define(object, Symbol.toStringTag, { configurable: true, value: tag });
    return object;
  };
  const defaultFor = (iface, name) => {
    for (let current = iface; current; current = parentOf[current]) {
      const values = shape.defaults[current];
      if (values && Object.prototype.hasOwnProperty.call(values, name)) return values[name];
    }
    return undefined;
  };
  const coerceLike = (encoded, value) => {
    if (!encoded) return value;
    if (encoded.t === 's') return value === null ? '' : String(value);
    if (encoded.t === 'n') return Number(value);
    if (encoded.t === 'b') return Boolean(value);
    return value;
  };
  const readValue = (self, brand, name, declared) => {
    if (Object.prototype.hasOwnProperty.call(brand.over, name)) return brand.over[name];
    if (brand.cache.has(name)) return brand.cache.get(name);
    const special = (declared && getters[declared + '.' + name]) || getters[brand.iface + '.' + name] || getters['*.' + name];
    if (special) return special.call(self, brand);
    const encoded = Object.prototype.hasOwnProperty.call(brand.values, name) ? brand.values[name] : defaultFor(brand.iface, name);
    if (encoded === undefined) {
      return undefined;
    }
    const value = decode(encoded);
    if (encoded.t === 'o' || encoded.t === 'a' || encoded.t === 'f') brand.cache.set(name, value);
    return value;
  };
  const read = (self, brand, name, declared) => {
    const value = exposed(readValue(self, brand, name, declared));
    return value;
  };
  const write = (self, brand, name, value, declared) => {
    const special = (declared && setters[declared + '.' + name]) || setters[brand.iface + '.' + name] || setters['*.' + name];
    if (special) return special.call(self, brand, value);
    const encoded = Object.prototype.hasOwnProperty.call(brand.values, name) ? brand.values[name] : defaultFor(brand.iface, name);
    brand.over[name] = coerceLike(encoded, value);
    brand.cache.delete(name);
  };
  const invoke = (self, brand, iface, name, args) => {
    const implementation = methods[iface + '.' + name] || methods['*.' + name];
    if (!implementation && typeof host.debugMissing === 'function') {
      try { host.debugMissing(iface + '.' + name); } catch (_) {}
    }
    const result = implementation ? implementation.call(self, brand, args) : undefined;
    return result;
  };
  const makeGetter = (iface, entry) => {
    const cacheKey = 'g:' + iface + ':' + entry.n;
    if (getterCache.has(cacheKey)) return getterCache.get(cacheKey);
    const name = entry.n;
    const promise = promiseMembers.has(iface + '.' + name + ':get');
    const getter = promise
      ? Object.getOwnPropertyDescriptor({ get [name]() { const brand = brandCheck(this, iface); if (!brand) return Promise.reject(brandError(iface, entry.g)); const value = read(this, brand, name, iface); return value === undefined ? pending() : value; } }, name).get
      : Object.getOwnPropertyDescriptor({ get [name]() { return read(this === undefined && iface === 'Window' ? g : this, brandOf(this, iface, entry.g), name, iface); } }, name).get;
    native(getter, entry.g, name);
    setLength(getter, entry.gl || 0);
    getterCache.set(cacheKey, getter);
    return getter;
  };
  const makeSetter = (iface, entry) => {
    const cacheKey = 's:' + iface + ':' + entry.n;
    if (getterCache.has(cacheKey)) return getterCache.get(cacheKey);
    const name = entry.n;
    const setter = Object.getOwnPropertyDescriptor({ set [name](value) { const self = this === undefined && iface === 'Window' ? g : this; write(self, brandOf(this, iface, entry.s), name, value, iface); } }, name).set;
    native(setter, entry.s, name);
    setLength(setter, entry.sl === undefined ? 1 : entry.sl);
    getterCache.set(cacheKey, setter);
    return setter;
  };
  const makeMethod = (iface, entry) => {
    const name = entry.n;
    if (name === '@@iterator' && (entry.fn === 'values' || entry.fn === 'entries')) return entry.fn === 'values' ? Array.prototype.values : Array.prototype.entries;
    const key = keyOf(name);
    const member = typeof key === 'symbol' ? entry.fn : name;
    const promise = promiseMembers.has(iface + '.' + name);
    const looseBrand = () => ({ iface, values: shape.defaults[iface] || {}, over: Object.create(null), cache: new Map(), children: null, parent: null, attrs: null, listeners: null, realm: api });
    const method = promise
      ? ({ [member](...args) { const brand = brandCheck(this, iface) || looseBrand(); const value = invoke(this, brand, iface, member, args); return value === undefined ? pending() : value; } })[member]
      : ({ [member](...args) { const self = this === undefined && iface === 'Window' ? g : this; return invoke(self, brandCheck(this, iface) || looseBrand(), iface, member, args); } })[member];
    nativeFunction(entry.fn || member, method);
    setLength(method, entry.l || 0);
    return method;
  };
  const installEntry = (target, iface, entry, ctor) => {
    const key = keyOf(entry.n);
    if (key === undefined) return;
    const flags = entry.f || '';
    if (entry.err) return;
    if (entry.k === 'i') {
      if (entry.n === 'constructor') define(target, 'constructor', { configurable: has(flags, 'c'), enumerable: has(flags, 'e'), writable: has(flags, 'w'), value: ctor });
      return;
    }
    if (entry.k === 'v') {
      define(target, key, { configurable: has(flags, 'c'), enumerable: has(flags, 'e'), writable: has(flags, 'w'), value: entry.v.t === 'ref' || entry.v.t === 'o' ? undefined : decode(entry.v) });
      return;
    }
    if (entry.k === 'm') {
      define(target, key, { configurable: has(flags, 'c'), enumerable: has(flags, 'e'), writable: has(flags, 'w'), value: makeMethod(iface, entry) });
      return;
    }
    if (entry.k === 'a') {
      define(target, key, { configurable: has(flags, 'c'), enumerable: has(flags, 'e'), get: entry.g ? makeGetter(iface, entry) : undefined, set: entry.s ? makeSetter(iface, entry) : undefined });
    }
  };
  let quietCreate = 0;
  const exposed = value => {
    if (host.resolveInterface && value !== null && typeof value === 'object') {
      const brand = brands.get(value);
      if (brand) host.resolveInterface(brand.iface);
    }
    return value;
  };
  const create = (iface, values) => {
    const info = infos[iface];
    const proto = protos[iface] || Object.prototype;
    const object = Object.create(proto);
    const brand = { iface: info ? info.cn : iface, values: values || shape.defaults[iface] || {}, over: Object.create(null), cache: new Map(), children: null, parent: null, attrs: null, listeners: null, realm: api };
    if (host.resolveInterface && !quietCreate) host.resolveInterface(brand.iface);
    if (brand.iface === 'Storage') return storageProxy(object, brand);
    brands.set(object, brand);
    let own = shape.own[iface];
    for (let current = parentOf[iface]; !own && current; current = parentOf[current]) own = shape.own[current];
    if (own) for (const entry of own) installEntry(object, brand.iface, entry, null);
    return object;
  };
  const construct = (info, args) => {
    const implementation = constructors[info.n];
    if (implementation) return implementation(args);
    const behavior = info.construct || 'TypeError: Illegal constructor.';
    if (isA(info.n, 'Event') && /At least 1 argument required/.test(behavior)) {
      if (args.length < 1) return throwCaptured(behavior);
      return eventInit(create(info.n), args[0], args[1]);
    }
    if (behavior.startsWith('ok')) return create(info.n);
    const required = /At least (\d+) arguments? required/.exec(behavior);
    if (required && args.length >= Number(required[1])) return create(info.n);
    try { globalThis.__fortLog && globalThis.__fortLog('ctor blocked ' + info.n + ' args=' + args.length + ' b=' + String(behavior).slice(0, 80)); } catch (_) {}
    return throwCaptured(behavior);
  };
  const makeConstructor = (info, proto) => {
    const behavior = info.call || 'TypeError: Illegal constructor.';
    const ctor = function () {
      if (new.target === undefined) {
        if (behavior === 'ok') return construct(info, Array.prototype.slice.call(arguments));
        return throwCaptured(behavior);
      }
      return construct(info, Array.prototype.slice.call(arguments));
    };
    define(ctor, 'prototype', { value: proto, writable: Boolean(info.pw), enumerable: false, configurable: false });
    nativeFunction(info.cn, ctor);
    setLength(ctor, info.l || 0);
    return ctor;
  };
  for (const info of shape.interfaces) {
    infos[info.n] = info;
    if (info.cn !== info.n) continue;
    parentOf[info.n] = info.pp && info.pp !== 'Object' && infos[info.pp] ? info.pp : (info.p || null);
    if (ES.has(info.n) && typeof g[info.n] === 'function') {
      ctors[info.n] = g[info.n];
      protos[info.n] = g[info.n].prototype;
      continue;
    }
    const proto = Object.create(info.pp && protos[info.pp] ? protos[info.pp] : Object.prototype);
    const ctor = makeConstructor(info, proto);
    if (info.p && ctors[info.p]) Object.setPrototypeOf(ctor, ctors[info.p]);
    for (const entry of info.st) installEntry(ctor, info.cn, entry, ctor);
    for (const entry of info.pr) installEntry(proto, info.cn, entry, ctor);
    ctors[info.n] = ctor;
    protos[info.n] = proto;
  }
  for (const info of shape.interfaces) {
    if (info.cn !== info.n) {
      ctors[info.n] = ctors[info.cn];
      protos[info.n] = protos[info.cn];
    }
  }
  const realmShape = shape[realmName];
  const windowValues = Object.assign({}, realmShape.windowValues);
  const profileWindow = (profile.window || {});
  const windowBrand = { iface: 'Window', values: windowValues, over: Object.create(null), cache: new Map(), children: null, parent: null, attrs: null, listeners: null, realm: null };
  for (const [name, value] of Object.entries(profileWindow)) windowBrand.over[name] = value;
  brands.set(g, windowBrand);
  const windowProperties = Object.create(protos.EventTarget);
  const windowPropertiesLevel = realmShape.chain.find(level => level.name === 'WindowProperties');
  if (windowPropertiesLevel) for (const entry of windowPropertiesLevel.own) installEntry(windowProperties, 'WindowProperties', entry, null);
  Object.setPrototypeOf(protos.Window, windowProperties);
  Object.setPrototypeOf(g, protos.Window);
  const existing = Object.create(null);
  for (const key of Reflect.ownKeys(g)) existing[typeof key === 'symbol' ? '@@' + key.description.replace(/^Symbol\./, '') : key] = Object.getOwnPropertyDescriptor(g, key);
  const keep = Object.create(null);
  for (const entry of realmShape.global) {
    const name = entry.n;
    if (/^\d+$/.test(name) || name === 'undefined' || name === 'NaN' || name === 'Infinity') continue;
    const key = keyOf(name);
    if (key === undefined) continue;
    const flags = entry.f || '';
    const previous = existing[name];
    keep[name] = true;
    if (previous && !previous.configurable) continue;
    if (previous) delete g[key];
    if (entry.k === 'i') {
      const value = ctors[name] || (previous && previous.value);
      if (value !== undefined) define(g, key, { configurable: has(flags, 'c'), enumerable: has(flags, 'e'), writable: has(flags, 'w'), value });
      continue;
    }
    if (entry.k === 'm') {
      let value = previous && 'value' in previous ? previous.value : undefined;
      if (value === undefined) value = hostGlobals[name] ? nativeFunction(entry.fn || name, hostGlobals[name]) : makeMethod('Window', entry);
      define(g, key, { configurable: has(flags, 'c'), enumerable: has(flags, 'e'), writable: has(flags, 'w'), value });
      continue;
    }
    if (entry.k === 'a') {
      define(g, key, { configurable: has(flags, 'c'), enumerable: has(flags, 'e'), get: entry.g ? makeGetter('Window', entry) : undefined, set: entry.s ? makeSetter('Window', entry) : undefined });
      continue;
    }
    if (entry.k === 'v') {
      let value = previous && 'value' in previous ? previous.value : undefined;
      if (value === undefined && name !== 'undefined') {
        const namespace = shape.namespaces[name];
        value = namespace ? namespaceObject(name, namespace) : entry.v.t === 'o' ? plainObject(entry.v.c) : entry.v.t === 'ref' ? undefined : decode(entry.v);
      }
      define(g, key, { configurable: has(flags, 'c'), enumerable: has(flags, 'e'), writable: has(flags, 'w'), value });
    }
  }
  for (const name of Object.keys(existing)) {
    if (keep[name] || name.startsWith('__waa') || !existing[name].configurable) continue;
    delete g[keyOf(name)];
  }
  function namespaceObject(name, namespace) {
    const object = {};
    for (const entry of namespace.own) {
      if (entry.n === '@@toStringTag') { define(object, Symbol.toStringTag, { configurable: true, value: entry.v.v }); continue; }
      if (entry.k === 'm') {
        const method = ({ [entry.n](...args) { const implementation = methods[name + '.' + entry.n]; if (implementation) return implementation.call(this, null, args); return undefined; } })[entry.n];
        nativeFunction(entry.fn || entry.n, method);
        setLength(method, entry.l || 0);
        define(object, entry.n, { configurable: has(entry.f, 'c'), enumerable: has(entry.f, 'e'), writable: has(entry.f, 'w'), value: method });
      } else if (entry.k === 'v') {
        define(object, entry.n, { configurable: has(entry.f, 'c'), enumerable: has(entry.f, 'e'), writable: has(entry.f, 'w'), value: entry.v.t === 'o' ? plainObject(entry.v.c) : decode(entry.v) });
      }
    }
    return object;
  }
  const api = {
    realm: realmName,
    create,
    brandOf: object => brands.get(object),
    singleton(path) {
      if (path === 'window') return g;
      if (singletons[path] !== undefined) return singletons[path];
      const spec = (realmName === 'top' && shape.topSingletons[path]) || shape.singletons[path];
      if (!spec) return undefined;
      const values = Object.assign({}, spec.values);
      const object = create(spec.iface, values);
      if (spec.iface === 'Storage') brands.get(object).area = path;
      const overrides = (profile.values || {})[path];
      if (overrides) { const brand = brands.get(object); for (const [name, value] of Object.entries(overrides)) brand.over[name] = value; }
      if (path === 'location' && profile.location) Object.assign(brands.get(object).over, profile.location);
      if (path === 'document' && profile.location) Object.assign(brands.get(object).over, { URL: profile.location.href, documentURI: profile.location.href, baseURI: profile.location.href, domain: profile.location.hostname, referrer: profile.location.origin + '/' });
      singletons[path] = object;
      if (path === 'document') {
        quietCreate++;
        const root = elementFor(object, 'html');
        const head = elementFor(object, 'head');
        const body = elementFor(object, 'body');
        quietCreate--;
        singletons['document.documentElement'] = root;
        singletons['document.head'] = head;
        singletons['document.body'] = body;
        insert(object, root, null);
        insert(root, head, null);
        insert(root, body, null);
      }
      return object;
    },
    ctor: name => ctors[name],
    proto: name => protos[name],
  };
  windowBrand.realm = api;
  const childrenOf = brand => brand.children || (brand.children = []);
  const brandFor = node => brands.get(node);
  const isElement = node => { const brand = brandFor(node); return Boolean(brand) && isA(brand.iface, 'Element'); };
  const connected = node => {
    for (let current = node; current; ) {
      const brand = brandFor(current);
      if (!brand) return false;
      if (isA(brand.iface, 'Document')) return true;
      current = brand.parent;
    }
    return false;
  };
  const detach = node => {
    const brand = brandFor(node);
    if (!brand || !brand.parent) return;
    const parentChildren = childrenOf(brandFor(brand.parent));
    const index = parentChildren.indexOf(node);
    if (index >= 0) parentChildren.splice(index, 1);
    brand.parent = null;
  };
  const insert = (parent, node, before) => {
    const parentBrand = brandFor(parent);
    const nodeBrand = brandFor(node);
    if (!nodeBrand) throw new TypeError("Node.appendChild: Argument 1 does not implement interface Node.");
    if (isA(nodeBrand.iface, 'DocumentFragment')) {
      for (const child of childrenOf(nodeBrand).slice()) insert(parent, child, before);
      return node;
    }
    detach(node);
    const list = childrenOf(parentBrand);
    const index = before ? list.indexOf(before) : -1;
    if (index >= 0) list.splice(index, 0, node); else list.push(node);
    nodeBrand.parent = parent;
    if (connected(node)) attached(node);
    return node;
  };
  const attached = node => {
    const brand = brandFor(node);
    if (brand.iface === 'HTMLIFrameElement' && !brand.contentWindow && host.createIframeWindow) {
      brand.contentWindow = host.createIframeWindow();
      host.setTimeout(() => { const event = create('Event', undefined); brandFor(event).over.isTrusted = true; dispatch(node, event, 'load'); }, 0);
    }
    for (const child of childrenOf(brand)) attached(child);
  };
  const tagName = brand => (brand.tag || '').toUpperCase();
  const walk = (root, visit) => {
    for (const child of childrenOf(brandFor(root))) {
      if (visit(child) === true) return true;
      if (walk(child, visit) === true) return true;
    }
    return false;
  };
  const matchesSelector = (node, selector) => {
    const brand = brandFor(node);
    if (!brand || !isA(brand.iface, 'Element')) return false;
    return selector.split(',').some(part => {
      const text = part.trim();
      // tag, #id, .class, and [attr] / [attr="v"] / [attr*="v"] / [attr^="v"] / [attr$="v"]
      const match = /^([a-zA-Z][\w-]*|\*)?((?:#[\w-]+|\.[\w-]+|\[[^\]]+\])*)$/.exec(text);
      if (!match) return false;
      if (match[1] && match[1] !== '*' && match[1].toLowerCase() !== (brand.tag || '')) return false;
      const rest = match[2] || '';
      for (const m of rest.matchAll(/#([\w-]+)|\.([\w-]+)|\[([\w-]+)([*^$|~]?=)?(?:"([^"]*)"|'([^']*)'|([^\]]+))?\]/g)) {
        if (m[1]) { if (attribute(brand, 'id') !== m[1]) return false; continue; }
        if (m[2]) {
          const classes = String(attribute(brand, 'class') || '').split(/\s+/);
          if (!classes.includes(m[2])) return false;
          continue;
        }
        const name = m[3], op = m[4] || '', val = m[5] ?? m[6] ?? m[7] ?? '';
        const actual = attribute(brand, name);
        if (op === '') { if (actual == null) return false; continue; }
        if (actual == null) return false;
        const a = String(actual), v = String(val).trim();
        if (op === '=') { if (a !== v) return false; }
        else if (op === '*=') { if (!a.includes(v)) return false; }
        else if (op === '^=') { if (!a.startsWith(v)) return false; }
        else if (op === '$=') { if (!a.endsWith(v)) return false; }
        else if (op === '~=') { if (!a.split(/\s+/).includes(v)) return false; }
        else if (op === '|=') { if (a !== v && !a.startsWith(v + '-')) return false; }
        else return false;
      }
      return true;
    });
  };
  const attribute = (brand, name) => brand.attrs ? brand.attrs.get(name) ?? null : null;
  const collection = (iface, items) => {
    const object = create(iface);
    items.forEach((item, index) => define(object, index, { configurable: true, enumerable: true, value: item }));
    brandFor(object).items = items;
    // length + iteration + item()/namedItem() are mandatory — vendor code keys off them
    try { define(object, 'length', { configurable: true, get: () => items.length }); } catch (_) { try { object.length = items.length; } catch (_) {} }
    try { object[Symbol.iterator] = items[Symbol.iterator].bind(items); } catch (_) {}
    try { object.item = (i) => items[i] ?? null; } catch (_) {}
    try {
      object.namedItem = (name) => items.find(it => {
        try { return attribute(brandFor(it), 'id') === name || attribute(brandFor(it), 'name') === name; } catch (_) { return false; }
      }) ?? null;
    } catch (_) {}
    return object;
  };
  const listenersOf = brand => brand.listeners || (brand.listeners = new Map());
  const listenerOptions = options => {
    if (options === null || typeof options !== 'object') return { capture: Boolean(options), once: false };
    return { capture: Boolean(options.capture), once: Boolean(options.once) };
  };
  const eventPath = target => {
    const path = [target];
    const brand = brandFor(target);
    if (!brand || brand.iface === 'Window') return path;
    for (let current = brand.parent; current; current = brandFor(current).parent) path.push(current);
    const last = path[path.length - 1];
    const lastBrand = brandFor(last);
    if (lastBrand && isA(lastBrand.iface, 'Document') && last === api.singleton('document')) path.push(g);
    return path;
  };
  const invokeListeners = (node, event, eventBrand, name, phase) => {
    const nodeBrand = brandFor(node);
    if (!nodeBrand) return;
    eventBrand.over.currentTarget = node;
    const list = nodeBrand.listeners ? (nodeBrand.listeners.get(name) || []).slice() : [];
    for (const entry of list) {
      if (eventBrand.stopImmediate) break;
      if (phase === 1 && !entry.capture) continue;
      if (phase === 3 && entry.capture) continue;
      if (entry.once) nodeBrand.listeners.set(name, nodeBrand.listeners.get(name).filter(item => item !== entry));
      const listener = entry.listener;
      if (typeof listener === 'function') listener.call(node, event);
      else if (listener && typeof listener.handleEvent === 'function') listener.handleEvent(event);
    }
    if (phase !== 1) {
      const handler = nodeBrand.over['on' + name];
      if (typeof handler === 'function' && !eventBrand.stopImmediate) handler.call(node, event);
    }
  };
  const dispatch = (target, event, type) => {
    const eventBrand = brandFor(event);
    if (type !== undefined) eventBrand.over.type = type;
    const name = String(readValue(event, eventBrand, 'type'));
    const bubbles = Boolean(readValue(event, eventBrand, 'bubbles'));
    eventBrand.over.target = target;
    eventBrand.stop = false;
    eventBrand.stopImmediate = false;
    const path = eventPath(target);
    for (let index = path.length - 1; index > 0 && !eventBrand.stop; index--) {
      eventBrand.over.eventPhase = 1;
      invokeListeners(path[index], event, eventBrand, name, 1);
    }
    if (!eventBrand.stop) {
      eventBrand.over.eventPhase = 2;
      invokeListeners(target, event, eventBrand, name, 2);
    }
    if (bubbles) {
      for (let index = 1; index < path.length && !eventBrand.stop; index++) {
        eventBrand.over.eventPhase = 3;
        invokeListeners(path[index], event, eventBrand, name, 3);
      }
    }
    eventBrand.over.currentTarget = null;
    eventBrand.over.eventPhase = 0;
    return !eventBrand.over.defaultPrevented;
  };
  const layoutRect = element => {
    if (realmName === 'top' && (element === api.singleton('document.body') || element === api.singleton('document.documentElement'))) {
      return [0, 0, g.innerWidth, g.innerHeight];
    }
    const w = layoutWidth(element), h = layoutHeight(element);
    return [0, 0, w, h];
  };
  const rect = (iface, [x, y, width, height]) => {
    const object = create(iface);
    Object.assign(brandFor(object).over, { x, y, width, height, top: y, left: x, right: x + width, bottom: y + height });
    return object;
  };
  const refreshTime = () => {
    const frame = 1000 / 60;
    const now = host.performanceNow();
    return Math.round((Math.floor((now - 0.66) / frame) * frame + 0.66) * 100) / 100;
  };
  const intersectionEntries = targets => targets.map(target => {
    const bounds = layoutRect(target);
    const viewport = realmName === 'top' ? [0, 0, g.innerWidth, g.innerHeight] : [0, 0, 0, 0];
    const intersecting = bounds[2] > 0 && bounds[3] > 0 && viewport[2] > 0;
    const entry = create('IntersectionObserverEntry');
    Object.assign(brandFor(entry).over, {
      time: refreshTime(),
      rootBounds: rect('DOMRectReadOnly', viewport),
      boundingClientRect: rect('DOMRectReadOnly', bounds),
      intersectionRect: rect('DOMRectReadOnly', intersecting ? bounds : [0, 0, 0, 0]),
      isIntersecting: intersecting,
      intersectionRatio: intersecting ? 1 : 0,
      target,
    });
    return entry;
  });
  const eventInit = (event, type, init) => {
    const brand = brandFor(event);
    brand.over.type = String(type);
    brand.over.timeStamp = g.performance ? g.performance.now() : 0;
    if (init && typeof init === 'object') {
      for (const name of attributesOf(brand.iface)) {
        if (name === 'isTrusted' || name === 'type' || init[name] === undefined) continue;
        brand.over[name] = coerceLike(brand.values[name] || defaultFor(brand.iface, name), init[name]);
      }
    }
    return event;
  };
  const attributeCache = new Map();
  const attributesOf = iface => {
    if (attributeCache.has(iface)) return attributeCache.get(iface);
    const names = [];
    for (let current = iface; current; current = parentOf[current]) {
      const info = infos[current];
      if (info) for (const entry of info.pr) if (entry.k === 'a') names.push(entry.n);
    }
    attributeCache.set(iface, names);
    return names;
  };
  const eventInterfaces = { event: 'Event', events: 'Event', htmlevents: 'Event', svgevents: 'Event', uievent: 'UIEvent', uievents: 'UIEvent', mouseevent: 'MouseEvent', mouseevents: 'MouseEvent', keyboardevent: 'KeyboardEvent', focusevent: 'FocusEvent', customevent: 'CustomEvent', messageevent: 'MessageEvent', compositionevent: 'CompositionEvent', dragevent: 'DragEvent', beforeunloadevent: 'BeforeUnloadEvent', hashchangeevent: 'HashChangeEvent', popstateevent: 'PopStateEvent', storageevent: 'StorageEvent', textevent: 'CompositionEvent', svgzoomevents: 'Event', devicemotionevent: 'DeviceMotionEvent', deviceorientationevent: 'DeviceOrientationEvent', scrollareaevent: 'Event', simplegestureevent: 'SimpleGestureEvent', xulcommandevent: 'XULCommandEvent', commandevent: 'Event', notifypaintevent: 'Event', timeevent: 'TimeEvent', mutationevent: 'MutationEvent', mutationevents: 'MutationEvent' };
  const elementFor = (document, name) => {
    const tag = String(name).toLowerCase();
    const iface = shape.tagMap[tag] || (tag.includes('-') ? 'HTMLElement' : 'HTMLUnknownElement');
    const element = create(iface, shape.defaults[iface]);
    const brand = brandFor(element);
    brand.tag = tag;
    brand.document = document;
    return element;
  };
  Object.assign(getters, {
    '*.parentNode': brand => brand.parent || null,
    '*.parentElement': brand => brand.parent && isElement(brand.parent) ? brand.parent : null,
    '*.childNodes': brand => collection('NodeList', childrenOf(brand).slice()),
    '*.children': brand => collection('HTMLCollection', childrenOf(brand).filter(isElement)),
    '*.firstChild': brand => childrenOf(brand)[0] || null,
    '*.lastChild': brand => childrenOf(brand)[childrenOf(brand).length - 1] || null,
    '*.firstElementChild': brand => childrenOf(brand).find(isElement) || null,
    '*.lastElementChild': brand => childrenOf(brand).filter(isElement).pop() || null,
    '*.childElementCount': brand => childrenOf(brand).filter(isElement).length,
    '*.isConnected': function () { return connected(this); },
    '*.nextSibling': function (brand) { if (!brand.parent) return null; const list = childrenOf(brandFor(brand.parent)); return list[list.indexOf(this) + 1] || null; },
    '*.previousSibling': function (brand) { if (!brand.parent) return null; const list = childrenOf(brandFor(brand.parent)); return list[list.indexOf(this) - 1] || null; },
    'Document.documentElement': brand => childrenOf(brand).find(isElement) || null,
    'Document.head': brand => { const root = childrenOf(brand).find(isElement); return root ? childrenOf(brandFor(root)).find(node => brandFor(node).tag === 'head') || null : null; },
    'Document.body': brand => { const root = childrenOf(brand).find(isElement); return root ? childrenOf(brandFor(root)).find(node => brandFor(node).tag === 'body') || null : null; },
    '*.ownerDocument': brand => isA(brand.iface, 'Document') ? null : (brand.document || api.singleton('document')),
    'Element.tagName': brand => tagName(brand),
    'Element.localName': brand => brand.tag,
    'Node.nodeName': function (brand) { if (isA(brand.iface, 'Element') && brand.tag) return tagName(brand); const encoded = brand.values.nodeName || defaultFor(brand.iface, 'nodeName'); return encoded ? decode(encoded) : undefined; },
    'Element.id': brand => attribute(brand, 'id') || '',
    'Element.className': brand => attribute(brand, 'class') || '',
    'Element.classList': function (brand) {
      const el = this;
      const list = () => { let cls = ''; try { cls = (el.getAttribute && el.getAttribute('class')) || ''; } catch (_) {} return String(cls).split(/\s+/).filter(Boolean); };
      const sync = l => { try { el.setAttribute('class', l.join(' ')); } catch (_) {} };
      return {
        get length() { return list().length; },
        get value() { return list().join(' '); },
        item: i => list()[i] || null,
        contains: c => list().includes(String(c)),
        add: function () { const l = list(); for (const c of arguments) { const s = String(c); if (s && !l.includes(s)) l.push(s); } sync(l); },
        remove: function () { const drop = new Set([...arguments].map(String)); sync(list().filter(x => !drop.has(x))); },
        toggle: function (c, force) { const l = list(); c = String(c); const want = force === undefined ? !l.includes(c) : !!force; if (want && !l.includes(c)) { l.push(c); sync(l); } else if (!want) sync(l.filter(x => x !== c)); return want; },
        replace: (o, n) => sync(list().map(x => x === String(o) ? String(n) : x)),
        get [Symbol.toStringTag]() { return 'DOMTokenList'; },
        [Symbol.iterator]: function* () { yield* list(); },
      };
    },
    'HTMLIFrameElement.contentWindow': function (brand) { if (!brand.contentWindow && connected(this) && host.createIframeWindow) brand.contentWindow = host.createIframeWindow(); return brand.contentWindow || null; },
    'HTMLElement.offsetHeight': function () { return layoutHeight(this); },
    'HTMLElement.offsetWidth': function () { return layoutWidth(this); },
    'HTMLElement.clientHeight': function () { return layoutHeight(this); },
    'HTMLElement.clientWidth': function () { return layoutWidth(this); },
    'HTMLElement.scrollHeight': function () { return layoutHeight(this); },
    'HTMLElement.scrollWidth': function () { return layoutWidth(this); },
    'HTMLIFrameElement.contentDocument': function (brand) { const window = getters['HTMLIFrameElement.contentWindow'].call(this, brand); return window ? window.document : null; },
    'Event.target': brand => brand.over.target === undefined ? null : brand.over.target,
    'Storage.length': brand => storageKeys(storageArea(brand)).length,
    'Performance.timeOrigin': () => host.timeOrigin,
    'Document.cookie': () => (host.cookieGet ? host.cookieGet() : ''),
    'Notification.permission': () => 'default',
    'Screen.orientation': () => 'landscape-primary',
  });
  Object.assign(setters, {
    'HTMLImageElement.src': function (brand, value) { trustedImage(this, brand, String(value)); },
    'Element.id': (brand, value) => { (brand.attrs || (brand.attrs = new Map())).set('id', String(value)); },
    'Element.className': (brand, value) => { (brand.attrs || (brand.attrs = new Map())).set('class', String(value)); },
    'HTMLTextAreaElement.value': (brand, value) => { brand.over.value = String(value).replace(/\r\n?/g, '\n'); },
    'Document.cookie': (brand, value) => { if (host.cookieSet) host.cookieSet(String(value)); },
  });
  const navigationEntries = () => {
    const entry = api.singleton('performance.navigationEntry');
    return entry ? [entry] : [];
  };
  const mediaMatches = text => {
    const match = /^\(\s*(min|max)-(width|height)\s*:\s*([\d.]+)px\s*\)$/.exec(text);
    if (!match) return false;
    const size = match[2] === 'width' ? g.innerWidth : g.innerHeight;
    return match[1] === 'min' ? size >= Number(match[3]) : size <= Number(match[3]);
  };
  const styleOf = element => {
    const brand = brandFor(element);
    const style = brand && brand.cache.get('style');
    return style ? brandFor(style).over : {};
  };
  const pixels = value => { const match = /^([\d.]+)px$/.exec(String(value || '')); return match ? Number(match[1]) : null; };
  const layoutHeight = element => {
    const brand = brandFor(element);
    if (!brand || !connected(element)) return 0;
    const style = styleOf(element);
    if (style.display === 'none') return 0;
    const explicit = pixels(style.height);
    if (explicit !== null) return explicit;
    const elements = childrenOf(brand).filter(isElement);
    if (elements.length) return elements.reduce((sum, child) => sum + layoutHeight(child), 0);
    const text = brand.over.textContent;
    if (!text) return 0;
    return pixels(style.lineHeight) ?? Math.round((pixels(style.fontSize) || 16) * 1.2);
  };
  // 文本宽度布局:span/inline 用 fontTextWidth(按字体差异化 —— JSF 字体探测)
  const layoutWidth = element => {
    const brand = brandFor(element);
    if (!brand || !connected(element)) return 0;
    const style = styleOf(element);
    if (style.display === 'none') return 0;
    const explicit = pixels(style.width);
    if (explicit !== null) return explicit;
    const elements = childrenOf(brand).filter(isElement);
    if (elements.length) return elements.reduce((sum, child) => sum + layoutWidth(child), 0);
    const text = brand.over.textContent;
    if (!text) return 0;
    const font = style.fontFamily || style.font || '16px sans-serif';
    const w = fontTextWidth(font, String(text));
    return Math.ceil(w);
  };
  const trustedImage = (element, brand, source) => {
    brand.over.src = source;
    brand.over.complete = false;
    const base = api.singleton('location') ? readValue(api.singleton('location'), brandFor(api.singleton('location')), 'href') : '';
    const origin = /^https?:\/\/[^/]+/.exec(base);
    let absolute = source;
    if (/^\/\//.test(source)) absolute = 'https:' + source;
    else if (/^\//.test(source) && origin) absolute = origin[0] + source;
    else if (!/^[a-z][a-z0-9+.-]*:/i.test(source)) absolute = base.replace(/[^/]*([?#].*)?$/, '') + source;
    brand.over.currentSrc = absolute;
    const finish = loaded => {
      brand.over.complete = true;
      const event = create('Event');
      Object.assign(brandFor(event).over, { type: loaded ? 'load' : 'error', timeStamp: host.performanceNow(), isTrusted: true });
      dispatch(element, event);
    };
    if (host.loadImage) host.loadImage(absolute, finish);
    else host.setTimeout(() => finish(false), 0);
  };
  const trusted = (brand, method, iface, args) => {
    const rule = brand.rules[method];
    if (typeof rule !== 'function') throw new TypeError("Policy " + readValue(null, brand, 'name') + "'s TrustedTypePolicyOptions did not specify a '" + method + "' member.");
    const value = rule(...args);
    const text = value === undefined || value === null ? '' : String(value);
    const object = create(iface);
    brandFor(object).text = text;
    host.trust(object, text);
    return object;
  };
  // keyHash 是 nsStringHashKey 经 PLDHashTable 混淆后的键哈希，低位留作冲突标记
  const keyHash = key => {
    let hash = 0;
    for (let index = 0; index < key.length; index++) hash = Math.imul(0x9E3779B9, ((hash << 5) | (hash >>> 27)) ^ key.charCodeAt(index));
    hash = Math.imul(hash, 0x9E3779B9) >>> 0;
    if (hash < 2) hash = (hash - 2) >>> 0;
    return (hash & ~1) >>> 0;
  };
  // keyTable 按 Firefox PLDHashTable 的槽位保存 Storage 键，键顺序即槽位顺序
  const keyTable = log2 => ({ log2, hashes: new Array(2 ** log2).fill(0), keys: new Array(2 ** log2).fill(null), count: 0, removed: 0 });
  const tableSlot = (table, key, hash, adding) => {
    const mask = table.hashes.length - 1;
    const step = (hash & mask) | 1;
    let index = hash >>> (32 - table.log2);
    let removed = -1;
    for (;;) {
      const stored = table.hashes[index];
      if (stored === 0) return adding && removed >= 0 ? removed : index;
      if (stored > 1 && (stored & ~1) >>> 0 === hash && table.keys[index] === key) return index;
      if (adding && removed < 0) {
        if (stored === 1) removed = index;
        else table.hashes[index] = (stored | 1) >>> 0;
      }
      index = (index - step) & mask;
    }
  };
  const tableResize = (table, log2) => {
    const { hashes, keys } = table;
    Object.assign(table, keyTable(log2), { count: table.count });
    const mask = table.hashes.length - 1;
    for (let index = 0; index < hashes.length; index++) {
      if (hashes[index] < 2) continue;
      const hash = (hashes[index] & ~1) >>> 0;
      const step = (hash & mask) | 1;
      let slot = hash >>> (32 - log2);
      while (table.hashes[slot] > 1) {
        table.hashes[slot] = (table.hashes[slot] | 1) >>> 0;
        slot = (slot - step) & mask;
      }
      table.hashes[slot] = hash;
      table.keys[slot] = keys[index];
    }
  };
  const tableAdd = (table, key) => {
    const capacity = table.hashes.length;
    if (table.count + table.removed >= capacity - (capacity >> 2)) tableResize(table, table.log2 + (table.removed >= capacity >> 2 ? 0 : 1));
    let hash = keyHash(key);
    const index = tableSlot(table, key, hash, true);
    if (table.hashes[index] > 1) return;
    if (table.hashes[index] === 1) {
      table.removed--;
      hash = (hash | 1) >>> 0;
    }
    table.hashes[index] = hash;
    table.keys[index] = key;
    table.count++;
  };
  const tableRemove = (table, key) => {
    const index = tableSlot(table, key, keyHash(key), false);
    if (table.hashes[index] < 2) return;
    if (table.hashes[index] & 1) {
      table.hashes[index] = 1;
      table.removed++;
    } else table.hashes[index] = 0;
    table.keys[index] = null;
    table.count--;
    const capacity = table.hashes.length;
    if (table.removed >= capacity >> 2 || (capacity > 8 && table.count <= capacity >> 2)) tableResize(table, Math.max(3, Math.ceil(Math.log2(Math.ceil(table.count * 4 / 3)))));
  };
  // storageArea 返回同一 agent 内同源 Realm 共享的存储区，localStorage 按键名顺序写入账户条目
  const storageArea = brand => {
    const name = brand.area;
    if (!host.storage[name]) {
      const items = new Map();
      const restored = name === 'localStorage' ? profile.localStorage || {} : {};
      for (const key of Object.keys(restored).sort()) items.set(key, String(restored[key]));
      host.storage[name] = { items, table: null, used: 0, snapshot: name === 'localStorage' };
    }
    return host.storage[name];
  };
  // storageTable 返回当前键表；localStorage 的快照在空闲 5 秒后结束，下次访问按存储区写入顺序重建
  const storageTable = area => {
    const now = Date.now();
    if (!area.table || (area.snapshot && now - area.used >= 5000)) {
      area.table = keyTable(3);
      for (const key of area.items.keys()) tableAdd(area.table, key);
    }
    area.used = now;
    return area.table;
  };
  const storageKeys = area => storageTable(area).keys.filter(key => key !== null);
  const storageSet = (area, key, value) => {
    const table = storageTable(area);
    if (!area.items.has(key)) tableAdd(table, key);
    area.items.set(key, value);
  };
  const storageRemove = (area, key) => {
    const table = storageTable(area);
    if (!area.items.has(key)) return;
    tableRemove(table, key);
    area.items.delete(key);
  };
  const domString = value => {
    if (typeof value === 'symbol') throw new TypeError("can't convert symbol to string");
    return String(value);
  };
  const requireArguments = (member, args, count) => {
    if (args.length < count) throw new TypeError(member + ': At least ' + count + (count === 1 ? ' argument' : ' arguments') + ' required, but only ' + args.length + ' passed');
  };
  const HostProxy = Proxy;
  const { has: reflectHas, get: reflectGet, getOwnPropertyDescriptor: reflectDescriptor, defineProperty: reflectDefine, deleteProperty: reflectDelete, ownKeys: reflectOwnKeys, getPrototypeOf: reflectPrototype } = Reflect;
  const hasOwn = (object, key) => reflectDescriptor(object, key) !== undefined;
  // storageProxy 为 Storage 实例提供 WebIDL 命名属性：原型链与自有属性上没有的键名可见，赋值与 defineProperty 写入存储，delete 删除条目
  function storageProxy(target, brand) {
    const named = key => {
      if (typeof key !== 'string') return false;
      const area = storageArea(brand);
      storageTable(area);
      if (!area.items.has(key) || hasOwn(target, key)) return false;
      const proto = reflectPrototype(target);
      return proto === null || !reflectHas(proto, key);
    };
    const proxy = new HostProxy(target, {
      get(target, key, receiver) {
        return named(key) ? storageArea(brand).items.get(key) : reflectGet(target, key, receiver);
      },
      has(target, key) {
        return named(key) || reflectHas(target, key);
      },
      getOwnPropertyDescriptor(target, key) {
        return named(key) ? { value: storageArea(brand).items.get(key), writable: true, enumerable: true, configurable: true } : reflectDescriptor(target, key);
      },
      defineProperty(target, key, descriptor) {
        if (typeof key !== 'string' || hasOwn(target, key)) return reflectDefine(target, key, descriptor);
        if (!('value' in descriptor) && !('writable' in descriptor)) throw new TypeError("can't define a getter/setter for element '" + JSON.stringify(key) + "' of Storage object");
        storageSet(storageArea(brand), key, domString(descriptor.value));
        return true;
      },
      deleteProperty(target, key) {
        if (!named(key)) return reflectDelete(target, key);
        storageRemove(storageArea(brand), key);
        return true;
      },
      ownKeys(target) {
        return storageKeys(storageArea(brand)).filter(named).concat(reflectOwnKeys(target));
      },
      preventExtensions() {
        throw new TypeError("can't prevent extensions on this object");
      },
    });
    brands.set(proxy, brand);
    return proxy;
  }
  // fingerprint surfaces (Forter/Arkose probes)
  const CANVAS_PNG = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==';
  // 常见 Windows 已安装字体 —— JSF 探测时这些给差异化宽度,泛型/未知字体
  // 回落到与 fallback 相同的宽度(探测判定"未安装")。
  const INSTALLED_FONTS = new Set([
    'arial', 'arial black', 'arial narrow', 'book antiqua', 'bookman old style',
    'calibri', 'cambria', 'cambria math', 'century gothic', 'century schoolbook',
    'comic sans ms', 'consolas', 'courier', 'courier new', 'franklin gothic medium',
    'garamond', 'georgia', 'impact', 'lucida console', 'lucida sans unicode',
    'malgun gothic', 'microsoft sans serif', 'monotype corsiva', 'ms gothic',
    'ms pgothic', 'ms sans serif', 'ms serif', 'palatino linotype', 'segoe print',
    'segoe script', 'segoe ui', 'sylfaen', 'tahoma', 'times new roman',
    'trebuchet ms', 'verdana', 'webdings', 'wingdings', 'yu gothic', 'meiryo',
    'corbel', 'constantia', 'candara', 'ebrima', 'gadugi', 'javanese text',
    'leelawadee ui', 'myanmar text', 'nirmala ui', 'simsun', 'mingliu', 'pmingliu',
    'ms mincho', 'ms pmincho', 'batang', 'gulim', 'dotum', 'malgun gothic',
    'cascadia mono', 'cascadia code',
  ]);
  const fontTextWidth = (font, text) => {
    const s = String(text ?? '');
    const fam = String(font || '10px sans-serif');
    // 解析 font 串里的第一个非泛型 family;px 大小近似乘进宽度
    const px = (fam.match(/([\d.]+)px/) || [])[1] ? Number((fam.match(/([\d.]+)px/) || [])[1]) : 10;
    const names = fam.split(/,\s*/).map(n => n.replace(/['"]/g, '').trim().toLowerCase());
    const generic = new Set(['monospace', 'sans-serif', 'serif', 'cursive', 'fantasy', 'system-ui', 'ui-monospace', 'ui-sans-serif', 'ui-serif']);
    const hit = names.find(n => INSTALLED_FONTS.has(n));
    if (!hit) return s.length * px * 0.8;
    let h = 0; for (let i = 0; i < hit.length; i++) h = (h * 31 + hit.charCodeAt(i)) >>> 0;
    return s.length * px * (0.72 + (h % 9) * 0.01);
  };
  const GL_EXTENSIONS = [
    'ANGLE_instanced_arrays', 'EXT_blend_minmax', 'EXT_color_buffer_float',
    'EXT_color_buffer_half_float', 'EXT_disjoint_timer_query',
    'EXT_disjoint_timer_query_webgl2', 'EXT_float_blend', 'EXT_frag_depth',
    'EXT_shader_texture_lod', 'EXT_sRGB', 'EXT_texture_compression_bptc',
    'EXT_texture_compression_rgtc', 'EXT_texture_filter_anisotropic',
    'EXT_texture_norm16', 'KHR_parallel_shader_compile', 'OES_draw_buffers_indexed',
    'OES_element_index_uint', 'OES_fbo_render_mipmap', 'OES_sample_variables',
    'OES_shader_multisample_interpolation', 'OES_standard_derivatives',
    'OES_texture_float', 'OES_texture_float_linear', 'OES_texture_half_float',
    'OES_texture_half_float_linear', 'OES_vertex_array_object', 'OVR_multiview2',
    'WEBGL_blend_func_extended', 'WEBGL_clip_cull_distance', 'WEBGL_compressed_texture_s3tc',
    'WEBGL_compressed_texture_s3tc_srgb', 'WEBGL_debug_renderer_info',
    'WEBGL_debug_shaders', 'WEBGL_depth_texture', 'WEBGL_draw_buffers',
    'WEBGL_lose_context', 'WEBGL_multi_draw', 'WEBGL_provoking_vertex',
  ];
  const glExt = (n) => { const o = plainObject('WebGLExtension'); if (n === 'WEBGL_debug_renderer_info') Object.assign(o, { UNMASKED_VENDOR_WEBGL: 37445, UNMASKED_RENDERER_WEBGL: 37446 }); else if (n === 'EXT_texture_filter_anisotropic') Object.assign(o, { TEXTURE_MAX_ANISOTROPY_EXT: 34046, MAX_TEXTURE_MAX_ANISOTROPY_EXT: 34047 }); else if (n === 'WEBGL_lose_context') Object.assign(o, { loseContext() {}, restoreContext() {} }); return o; };
  const GL_PARAMS = {
    7936: 'WebKit', 7937: 'WebKit WebGL', 7938: 'WebGL 1.0 (OpenGL ES 2.0 Chromium)',
    35724: 'WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)',
    37445: 'Google Inc. (Intel)',
    37446: 'ANGLE (Intel, Intel(R) UHD Graphics 630 Direct3D11 vs_5_0 ps_5_0, D3D11)',
    3379: 16384, 3386: [32767, 32767], 33901: [1, 1024], 33902: [1, 1],
    34024: 16384, 34076: 16384, 3410: 4, 3411: 8, 3412: 8, 3413: 8, 3414: 8,
    3415: 0, 34921: 16, 34930: 16, 35660: 16, 35661: 32,
    36063: 4, 36347: 4096, 36348: 30, 36349: 1024, 36497: 16,
    3856: 4, 32883: 2048, 35071: 2048, 35379: 24, 35371: 14, 35373: 14,
    35376: 65536, 35380: 24, 34852: 8, 36183: 4, 35375: 65536,
    2849: 255, 7935: 'WebGL 1.0 (OpenGL ES 2.0 Chromium)',
  };
  const GL_PARAMS2 = Object.assign({}, GL_PARAMS, {
    7938: 'WebGL 2.0 (OpenGL ES 3.0 Chromium)',
    7935: 'WebGL 2.0 (OpenGL ES 3.0 Chromium)',
    36348: 60, 35661: 192, 35657: 4, 34964: 96, 36283: 16384,
  });
  const makeGLContext = (self, brand, type, offscreen, attrs) => {
    const t = type.toLowerCase();
    if (t === '2d') {
      if (offscreen) {
        if (!brand.context2d) brand.context2d = create('OffscreenCanvasRenderingContext2D');
        return brand.context2d;
      }
      if (!brand.context2d) { brand.context2d = create('CanvasRenderingContext2D'); if (self) brandFor(brand.context2d).over.canvas = self; }
      return brand.context2d;
    }
    if (t === 'bitmaprenderer') {
      if (!brand.contextBR) brand.contextBR = create('ImageBitmapRenderingContext');
      return brand.contextBR;
    }
    const gl2 = t === 'webgl2';
    if (t === 'webgl' || t === 'experimental-webgl' || gl2) {
      const key = gl2 ? 'contextGL2' : 'contextGL';
      if (!brand[key]) {
        const ctx = create(gl2 ? 'WebGL2RenderingContext' : 'WebGLRenderingContext');
        const b = brandFor(ctx);
        if (self) b.over.canvas = self;
        brand[key] = ctx;
      }
      return brand[key];
    }
    return null;
  };

  // DOMTokenList —— classList 的 add/remove/contains/toggle 走宿主元素的 class 属性
  const tokenListOf = (self, brand) => {
    const el = brand.over && brand.over.el;
    const eb = el && brandFor(el);
    const cls = eb ? (attribute(eb, 'class') || '') : (brand.values.value || '');
    return String(cls).split(/\s+/).filter(Boolean);
  };
  const tokenListSync = (self, brand, list) => {
    const el = brand.over && brand.over.el;
    const eb = el && brandFor(el);
    if (eb) (eb.attrs || (eb.attrs = new Map())).set('class', list.join(' '));
    else brand.values.value = list.join(' ');
  };
  Object.assign(methods, {
    'DOMTokenList.add': function (brand, args) { try { host.debugMissing && host.debugMissing('DOMTokenList.add.run'); } catch (_) {} const l = tokenListOf(this, brand); for (const a of args) { const c = String(a); if (c && !l.includes(c)) l.push(c); } tokenListSync(this, brand, l); },
    'DOMTokenList.remove': function (brand, args) { const drop = new Set([...args].map(String)); tokenListSync(this, brand, tokenListOf(this, brand).filter(x => !drop.has(x))); },
    'DOMTokenList.contains': function (brand, [c]) { return tokenListOf(this, brand).includes(String(c)); },
    'DOMTokenList.toggle': function (brand, [c, force]) { const l = tokenListOf(this, brand); c = String(c); const has = l.includes(c); const want = force === undefined ? !has : !!force; if (want && !has) { l.push(c); tokenListSync(this, brand, l); } else if (!want && has) { tokenListSync(this, brand, l.filter(x => x !== c)); } return want; },
    'DOMTokenList.item': function (brand, [i]) { return tokenListOf(this, brand)[Number(i)] || null; },
    'EventTarget.addEventListener': (brand, [type, listener, options]) => {
      if (listener == null) return;
      const parsed = listenerOptions(options);
      const list = listenersOf(brand).get(String(type)) || [];
      if (!list.some(entry => entry.listener === listener && entry.capture === parsed.capture)) list.push({ listener, capture: parsed.capture, once: parsed.once });
      listenersOf(brand).set(String(type), list);
    },
    'EventTarget.removeEventListener': (brand, [type, listener, options]) => {
      const capture = listenerOptions(options).capture;
      const list = listenersOf(brand).get(String(type)) || [];
      listenersOf(brand).set(String(type), list.filter(entry => entry.listener !== listener || entry.capture !== capture));
    },
    'EventTarget.dispatchEvent': function (brand, [event]) { brandOf(event, 'Event', 'dispatchEvent'); return dispatch(this, event); },
    'Node.appendChild': function (brand, [node]) { return insert(this, node, null); },
    'Node.insertBefore': function (brand, [node, before]) { return insert(this, node, before || null); },
    'Node.removeChild': function (brand, [node]) { detach(node); return node; },
    'Node.replaceChild': function (brand, [node, old]) { insert(this, node, old); detach(old); return old; },
    'Node.contains': function (brand, [node]) { if (node === this) return true; return walk(this, child => child === node); },
    'Node.hasChildNodes': brand => childrenOf(brand).length > 0,
    'Node.cloneNode': function (brand) { const clone = create(brand.iface, brand.values); Object.assign(brandFor(clone), { tag: brand.tag, document: brand.document, attrs: brand.attrs ? new Map(brand.attrs) : null }); return clone; },
    'Element.remove': function () { detach(this); },
    'Element.append': function (brand, nodes) { for (const node of nodes) insert(this, typeof node === 'string' ? api.singleton('document').createTextNode(node) : node, null); },
    'Element.prepend': function (brand, nodes) { for (const node of nodes.reverse()) insert(this, typeof node === 'string' ? api.singleton('document').createTextNode(node) : node, childrenOf(brand)[0] || null); },
    'Element.getAttribute': (brand, [name]) => attribute(brand, String(name).toLowerCase()),
    'Element.setAttribute': (brand, [name, value]) => { (brand.attrs || (brand.attrs = new Map())).set(String(name).toLowerCase(), String(value)); },
    'Element.removeAttribute': (brand, [name]) => { if (brand.attrs) brand.attrs.delete(String(name).toLowerCase()); },
    'Element.hasAttribute': (brand, [name]) => Boolean(brand.attrs && brand.attrs.has(String(name).toLowerCase())),
    'Element.getAttributeNames': brand => brand.attrs ? [...brand.attrs.keys()] : [],
    'Element.matches': function (brand, [selector]) { return matchesSelector(this, String(selector)); },
  'Element.closest': function (brand, [selector]) {
    for (let cur = this; cur && isElement(cur); cur = brandFor(cur).parent) {
      if (matchesSelector(cur, String(selector))) return cur;
    }
    return null;
  },
    'Element.getElementsByTagName': function (brand, [name]) { const found = []; walk(this, node => { if (isElement(node) && (name === '*' || brandFor(node).tag === String(name).toLowerCase())) found.push(node); }); return collection('HTMLCollection', found); },
    'Element.getElementsByClassName': function (brand, [name]) { const found = []; walk(this, node => { if (matchesSelector(node, '.' + String(name).trim().split(/\s+/).join('.'))) found.push(node); }); return collection('HTMLCollection', found); },
    'Element.querySelector': function (brand, [selector]) { let found = null; walk(this, node => { if (matchesSelector(node, String(selector))) { found = node; return true; } }); return found; },
    'Element.querySelectorAll': function (brand, [selector]) { const found = []; walk(this, node => { if (matchesSelector(node, String(selector))) found.push(node); }); return collection('NodeList', found); },
    'Element.getBoundingClientRect': function () { return rect('DOMRect', layoutRect(this)); },
    'HTMLElement.click': function () {
      const event = create('PointerEvent');
      Object.assign(brandFor(event).over, { type: 'click', bubbles: true, cancelable: true, composed: true, detail: 0, view: null, pointerId: -1, pointerType: '', width: 1, height: 1, pressure: 0, isPrimary: true, altitudeAngle: Math.PI / 2, azimuthAngle: 0, timeStamp: host.performanceNow() });
      dispatch(this, event);
    },
    'IntersectionObserver.observe': function (brand, [target]) {
      brandOf(target, 'Element', 'observe');
      if (!brand.targets.includes(target)) brand.targets.push(target);
      const observer = this;
      host.setTimeout(() => { if (brand.targets.includes(target)) brand.callback.call(observer, intersectionEntries([target]), observer); }, 16);
    },
    'IntersectionObserver.unobserve': (brand, [target]) => { brand.targets = brand.targets.filter(item => item !== target); },
    'IntersectionObserver.disconnect': brand => { brand.targets = []; },
    'IntersectionObserver.takeRecords': () => [],
    'GPU.requestAdapter': () => Promise.resolve(null),
    'Element.getClientRects': () => collection('DOMRectList', []),
    // ── forter/fingerprinting surface ──
    'MediaDevices.enumerateDevices': () => Promise.resolve([]),
    'ServiceWorkerContainer.getRegistrations': () => Promise.resolve([]),
    'SpeechSynthesis.getVoices': () => [
      { name: 'Microsoft Xiaoxiao - Chinese (China)', lang: 'zh-CN', localService: true, default: true, voiceURI: 'urn:tts-ivo:9d16dc4a-a6b7-45cc-a0b4-9f0d04b4d9fd:Microsoft Xiaoxiao' },
      { name: 'Microsoft Huihui - Chinese (China)', lang: 'zh-CN', localService: true, default: false, voiceURI: 'urn:tts-ivo:9d16dc4a-a6b7-45cc-a0b4-9f0d04b4d9fd:Microsoft Huihui' },
      { name: 'Microsoft Zira - English (United States)', lang: 'en-US', localService: true, default: false, voiceURI: 'urn:tts-ivo:9d16dc4a-a6b7-45cc-a0b4-9f0d04b4d9fd:Microsoft Zira' },
      { name: 'Microsoft David - English (United States)', lang: 'en-US', localService: true, default: false, voiceURI: 'urn:tts-ivo:9d16dc4a-a6b7-45cc-a0b4-9f0d04b4d9fd:Microsoft David' },
    ],
    'Performance.setResourceTimingBufferSize': () => {},
    'Performance.clearResourceTimings': () => {},
    'Performance.mark': () => {},
    'Performance.measure': () => create('PerformanceMeasure'),
    'CSSStyleDeclaration.getPropertyValue': (brand, [name]) => {
      const k = String(name);
      return brand.values[k] !== undefined ? decode(brand.values[k]) : (brand.over[k] ?? '');
    },
    'CSSStyleDeclaration.setProperty': (brand, [name, value]) => { brand.over[String(name)] = String(value); },
    'CanvasRenderingContext2D.fillText': () => {},
    'CanvasRenderingContext2D.strokeText': () => {},
    'CanvasRenderingContext2D.measureText': (brand, [text]) => create('TextMetrics', { width: { t: 'n', v: fontTextWidth(brand.over && brand.over.font, text) } }),
    'CanvasRenderingContext2D.fillRect': () => {},
    'CanvasRenderingContext2D.strokeRect': () => {},
    'CanvasRenderingContext2D.clearRect': () => {},
    'CanvasRenderingContext2D.beginPath': () => {},
    'CanvasRenderingContext2D.closePath': () => {},
    'CanvasRenderingContext2D.moveTo': () => {},
    'CanvasRenderingContext2D.lineTo': () => {},
    'CanvasRenderingContext2D.arc': () => {},
    'CanvasRenderingContext2D.arcTo': () => {},
    'CanvasRenderingContext2D.bezierCurveTo': () => {},
    'CanvasRenderingContext2D.quadraticCurveTo': () => {},
    'CanvasRenderingContext2D.rect': () => {},
    'CanvasRenderingContext2D.fill': () => {},
    'CanvasRenderingContext2D.stroke': () => {},
    'CanvasRenderingContext2D.clip': () => {},
    'CanvasRenderingContext2D.save': () => {},
    'CanvasRenderingContext2D.restore': () => {},
    'CanvasRenderingContext2D.translate': () => {},
    'CanvasRenderingContext2D.scale': () => {},
    'CanvasRenderingContext2D.rotate': () => {},
    'CanvasRenderingContext2D.transform': () => {},
    'CanvasRenderingContext2D.setTransform': () => {},
    'CanvasRenderingContext2D.resetTransform': () => {},
    'CanvasRenderingContext2D.drawImage': () => {},
    'CanvasRenderingContext2D.drawFocusIfNeeded': () => {},
    'CanvasRenderingContext2D.setLineDash': () => {},
    'CanvasRenderingContext2D.getLineDash': () => [],
    'CanvasRenderingContext2D.createLinearGradient': () => create('CanvasGradient'),
    'CanvasRenderingContext2D.createRadialGradient': () => create('CanvasGradient'),
    'CanvasRenderingContext2D.createConicGradient': () => create('CanvasGradient'),
    'CanvasRenderingContext2D.createPattern': () => create('CanvasPattern'),
    'CanvasRenderingContext2D.createImageData': (brand, [w, h]) => create('ImageData'),
    'CanvasRenderingContext2D.getImageData': function (brand, [x, y, w, h]) {
      const d = create('ImageData');
      const len = Math.max(0, (Number(w) || 0) * (Number(h) || 0) * 4);
      brandFor(d).over.data = new Uint8ClampedArray(len);
      brandFor(d).over.width = Number(w) || 0;
      brandFor(d).over.height = Number(h) || 0;
      return d;
    },
    'CanvasRenderingContext2D.putImageData': () => {},
    'CanvasRenderingContext2D.isPointInPath': () => false,
    'CanvasRenderingContext2D.isPointInStroke': () => false,
    'CanvasGradient.addColorStop': () => {},
    'HTMLCanvasElement.toDataURL': () => CANVAS_PNG,
    'HTMLCanvasElement.toBlob': (brand, [cb]) => { if (typeof cb === 'function') cb(new Blob([atob(CANVAS_PNG.slice(22))], { type: 'image/png' })); },
    'WebGLRenderingContext.getParameter': (brand, [p]) => (brand.over['p' + p] !== undefined ? brand.over['p' + p] : (GL_PARAMS[p] !== undefined ? GL_PARAMS[p] : null)),
    'WebGLRenderingContext.getSupportedExtensions': () => GL_EXTENSIONS.slice(),
    'WebGLRenderingContext.getExtension': (brand, [name]) => { const n = String(name); if (!GL_EXTENSIONS.includes(n)) return null; return glExt(n); },
    'WebGLRenderingContext.getShaderPrecisionFormat': () => { const o = create('WebGLShaderPrecisionFormat'); Object.assign(brandFor(o).over, { rangeMin: 127, rangeMax: 127, precision: 23 }); return o; },
    'WebGLRenderingContext.getContextAttributes': () => Object.assign(plainObject('WebGLContextAttributes'), { alpha: true, antialias: true, depth: true, desynchronized: false, failIfMajorPerformanceCaveat: false, powerPreference: 'default', premultipliedAlpha: true, preserveDrawingBuffer: false, stencil: false, xrCompatible: false }),
    'WebGLRenderingContext.getError': () => 0,
    'WebGLRenderingContext.isContextLost': () => false,
    'WebGLRenderingContext.checkFramebufferStatus': () => 36053,
    'WebGLRenderingContext.getShaderParameter': (brand, [s, pname]) => { const v = { 35713: true, 35718: 0, 35719: 0 }; return pname in v ? v[pname] : true; },
    'WebGLRenderingContext.getProgramParameter': (brand, [p, pname]) => { const v = { 35714: true, 35715: 4, 35716: 0, 35717: 0, 35718: 0, 35719: 0 }; return pname in v ? v[pname] : true; },
    'WebGLRenderingContext.getShaderInfoLog': () => '',
    'WebGLRenderingContext.getProgramInfoLog': () => '',
    'WebGLRenderingContext.getActiveAttrib': (brand, [p, i]) => { const o = create('WebGLActiveInfo'); Object.assign(brandFor(o).over, { name: 'aVertexPosition', size: 1, type: 35665 }); return o; },
    'WebGLRenderingContext.getActiveUniform': (brand, [p, i]) => { const o = create('WebGLActiveInfo'); Object.assign(brandFor(o).over, { name: 'uModelViewMatrix', size: 1, type: 35675 }); return o; },
    'WebGLRenderingContext.getUniformLocation': () => create('WebGLUniformLocation'),
    'WebGLRenderingContext.getAttribLocation': () => 0,
    'WebGLRenderingContext.getBufferParameter': () => 34661,
    'WebGLRenderingContext.getVertexAttrib': () => null,
    'WebGLRenderingContext.getVertexAttribOffset': () => 0,
    'WebGLRenderingContext.createShader': () => create('WebGLShader'),
    'WebGLRenderingContext.createProgram': () => create('WebGLProgram'),
    'WebGLRenderingContext.createBuffer': () => create('WebGLBuffer'),
    'WebGLRenderingContext.createTexture': () => create('WebGLTexture'),
    'WebGLRenderingContext.createFramebuffer': () => create('WebGLFramebuffer'),
    'WebGLRenderingContext.createRenderbuffer': () => create('WebGLRenderbuffer'),
    'WebGLRenderingContext.createUniformLocation': () => create('WebGLUniformLocation'),
    'WebGLRenderingContext.getShaderSource': () => '',
    'WebGLRenderingContext.isShader': () => false,
    'WebGLRenderingContext.isProgram': () => false,
    'WebGLRenderingContext.isBuffer': () => false,
    'WebGLRenderingContext.isTexture': () => false,
    'WebGLRenderingContext.isFramebuffer': () => false,
    'WebGLRenderingContext.isRenderbuffer': () => false,
    'WebGLRenderingContext.getTexParameter': () => null,
    'WebGLRenderingContext.getUniform': () => null,
    'WebGLRenderingContext.getAttachedShaders': () => [],
    'WebGLRenderingContext.getFramebufferAttachmentParameter': () => null,
    'WebGLRenderingContext.getRenderbufferParameter': () => null,
    'WebGLRenderingContext.getParameterExp': () => null,
    'WebGLRenderingContext.clearColor': () => {},
    'WebGLRenderingContext.clear': () => {},
    'WebGLRenderingContext.enable': () => {},
    'WebGLRenderingContext.disable': () => {},
    'WebGLRenderingContext.depthFunc': () => {},
    'WebGLRenderingContext.viewport': () => {},
    'WebGLRenderingContext.scissor': () => {},
    'WebGLRenderingContext.blendFunc': () => {},
    'WebGLRenderingContext.drawArrays': () => {},
    'WebGLRenderingContext.drawElements': () => {},
    'WebGLRenderingContext.flush': () => {},
    'WebGLRenderingContext.finish': () => {},
    'WebGLRenderingContext.shaderSource': () => {},
    'WebGLRenderingContext.compileShader': () => {},
    'WebGLRenderingContext.attachShader': () => {},
    'WebGLRenderingContext.linkProgram': () => {},
    'WebGLRenderingContext.useProgram': () => {},
    'WebGLRenderingContext.bindBuffer': () => {},
    'WebGLRenderingContext.bufferData': () => {},
    'WebGLRenderingContext.enableVertexAttribArray': () => {},
    'WebGLRenderingContext.vertexAttribPointer': () => {},
    'WebGLRenderingContext.uniformMatrix4fv': () => {},
    'WebGLRenderingContext.uniform4f': () => {},
    'WebGLRenderingContext.readPixels': (brand, [x, y, w, h, format, type, pixels]) => { if (pixels && pixels.length) for (let i = 0; i < pixels.length; i++) pixels[i] = (i * 37) & 0xff; },
    'WebGL2RenderingContext.clearColor': () => {},
    'WebGL2RenderingContext.clear': () => {},
    'WebGL2RenderingContext.enable': () => {},
    'WebGL2RenderingContext.disable': () => {},
    'WebGL2RenderingContext.depthFunc': () => {},
    'WebGL2RenderingContext.viewport': () => {},
    'WebGL2RenderingContext.drawArrays': () => {},
    'WebGL2RenderingContext.readPixels': (brand, [x, y, w, h, format, type, pixels]) => { if (pixels && pixels.length) for (let i = 0; i < pixels.length; i++) pixels[i] = (i * 37) & 0xff; },
    'MediaSource.isTypeSupported': (brand, [t]) => { const s = String(t || '').toLowerCase(); return /mp4|webm|avc1|av1|vp8|vp9|h264|h265|hevc|opus|vorbis|mp4a/.test(s) && !/h266|vvc/.test(s); },
    'MediaSource.addSourceBuffer': () => create('SourceBuffer'),
    'URLSearchParams.forEach': (brand, [cb, tA]) => { for (const [k, v] of (brand.over._pairs || []).slice()) cb && cb.call(tA, v, k, null); },
    'URLSearchParams.delete': (brand, [k, v]) => { const p = brand.over._pairs || []; brand.over._pairs = v === undefined ? p.filter(x => x[0] !== String(k)) : p.filter(x => !(x[0] === String(k) && x[1] === String(v))); },
    'URLSearchParams.get': (brand, [k]) => { const p = (brand.over._pairs || []).find(x => x[0] === String(k)); return p ? p[1] : null; },
    'URLSearchParams.getAll': (brand, [k]) => (brand.over._pairs || []).filter(x => x[0] === String(k)).map(x => x[1]),
    'URLSearchParams.has': (brand, [k, v]) => (brand.over._pairs || []).some(x => v === undefined ? x[0] === String(k) : (x[0] === String(k) && x[1] === String(v))),
    'URLSearchParams.set': (brand, [k, v]) => { const p = brand.over._pairs || []; brand.over._pairs = p.filter(x => x[0] !== String(k)); brand.over._pairs.push([String(k), String(v)]); },
    'URLSearchParams.append': (brand, [k, v]) => { (brand.over._pairs || (brand.over._pairs = [])).push([String(k), String(v)]); },
    'URLSearchParams.sort': (brand) => { (brand.over._pairs || []).sort((a, b) => a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0); },
    'URLSearchParams.keys': (brand) => (brand.over._pairs || []).map(x => x[0])[Symbol.iterator](),
    'URLSearchParams.values': (brand) => (brand.over._pairs || []).map(x => x[1])[Symbol.iterator](),
    'URLSearchParams.entries': (brand) => (brand.over._pairs || []).map(x => x.slice())[Symbol.iterator](),
    'URLSearchParams.toString': (brand) => (brand.over._pairs || []).map(([k, v]) => encodeURIComponent(k).replace(/%20/g, '+') + '=' + encodeURIComponent(v).replace(/%20/g, '+')).join('&'),
    'Navigation.entries': () => [],
    'Navigation.navigate': () => ({ committed: Promise.resolve(null), finished: Promise.resolve(null) }),
    'Navigation.reload': () => ({}),
    'Navigation.addEventListener': () => {},
    'Navigation.removeEventListener': () => {},
    'HTMLElement.focus': () => {},
    'HTMLElement.blur': () => {},
    'HTMLElement.scrollIntoView': () => {},
    'Element.insertAdjacentElement': function (brand, [pos, el]) {
      const t = String(pos).toLowerCase();
      try {
        // 环保护:把自身/祖先插进去会让 parent 成环 → connected() 死循环
        for (let p = this; p; ) { if (p === el) return el; p = brandFor(p) && brandFor(p).parent; }
        if (t === 'beforeend') return insert(this, el, null);
        if (t === 'afterbegin') return insert(this, el, childrenOf(brand)[0] || null);
        if ((t === 'beforebegin' || t === 'afterend') && brand.parent) {
          const list = childrenOf(brandFor(brand.parent));
          if (t === 'beforebegin') return insert(brand.parent, el, this);
          const ix = list.indexOf(this);
          return insert(brand.parent, el, ix >= 0 && ix + 1 < list.length ? list[ix + 1] : null);
        }
      } catch (e) {}
      return el;
    },
    'Element.insertAdjacentText': (brand, [pos, txt]) => {},
    'Element.insertAdjacentHTML': (brand, [pos, html]) => {},
    'WebGL2RenderingContext.getParameter': (brand, [p]) => (brand.over['p' + p] !== undefined ? brand.over['p' + p] : (GL_PARAMS2[p] !== undefined ? GL_PARAMS2[p] : null)),
    'WebGL2RenderingContext.getSupportedExtensions': () => GL_EXTENSIONS.slice(),
    'WebGL2RenderingContext.getExtension': (brand, [name]) => { const n = String(name); if (!GL_EXTENSIONS.includes(n)) return null; return glExt(n); },
    'WebGL2RenderingContext.getShaderPrecisionFormat': () => { const o = create('WebGLShaderPrecisionFormat'); Object.assign(brandFor(o).over, { rangeMin: 127, rangeMax: 127, precision: 23 }); return o; },
    'WebGL2RenderingContext.getContextAttributes': () => Object.assign(plainObject('WebGLContextAttributes'), { alpha: true, antialias: true, depth: true, desynchronized: false, failIfMajorPerformanceCaveat: false, powerPreference: 'default', premultipliedAlpha: true, preserveDrawingBuffer: false, stencil: false, xrCompatible: false }),
    'WebGL2RenderingContext.getError': () => 0,
    'WebGL2RenderingContext.isContextLost': () => false,
    'WebGL2RenderingContext.checkFramebufferStatus': () => 36053,
    'WebGL2RenderingContext.getShaderParameter': (brand, [s, pname]) => { const v = { 35713: true, 35718: 0, 35719: 0 }; return pname in v ? v[pname] : true; },
    'WebGL2RenderingContext.getProgramParameter': (brand, [p, pname]) => { const v = { 35714: true, 35715: 4, 35716: 0, 35717: 0, 35718: 0, 35719: 0 }; return pname in v ? v[pname] : true; },
    'WebGL2RenderingContext.getShaderInfoLog': () => '',
    'WebGL2RenderingContext.getProgramInfoLog': () => '',
    'WebGL2RenderingContext.getActiveAttrib': (brand, [p, i]) => { const o = create('WebGLActiveInfo'); Object.assign(brandFor(o).over, { name: 'aVertexPosition', size: 1, type: 35665 }); return o; },
    'WebGL2RenderingContext.getActiveUniform': (brand, [p, i]) => { const o = create('WebGLActiveInfo'); Object.assign(brandFor(o).over, { name: 'uModelViewMatrix', size: 1, type: 35675 }); return o; },
    'WebGL2RenderingContext.getUniformLocation': () => create('WebGLUniformLocation'),
    'WebGL2RenderingContext.getAttribLocation': () => 0,
    'WebGL2RenderingContext.getBufferParameter': () => 34661,
    'WebGL2RenderingContext.getVertexAttrib': () => null,
    'WebGL2RenderingContext.getVertexAttribOffset': () => 0,
    'WebGL2RenderingContext.createShader': () => create('WebGLShader'),
    'WebGL2RenderingContext.createProgram': () => create('WebGLProgram'),
    'WebGL2RenderingContext.createBuffer': () => create('WebGLBuffer'),
    'WebGL2RenderingContext.createTexture': () => create('WebGLTexture'),
    'WebGL2RenderingContext.createFramebuffer': () => create('WebGLFramebuffer'),
    'WebGL2RenderingContext.createRenderbuffer': () => create('WebGLRenderbuffer'),
    'WebGL2RenderingContext.createUniformLocation': () => create('WebGLUniformLocation'),
    'WebGL2RenderingContext.getShaderSource': () => '',
    'WebGL2RenderingContext.isShader': () => false,
    'WebGL2RenderingContext.isProgram': () => false,
    'WebGL2RenderingContext.isBuffer': () => false,
    'WebGL2RenderingContext.isTexture': () => false,
    'WebGL2RenderingContext.isFramebuffer': () => false,
    'WebGL2RenderingContext.isRenderbuffer': () => false,
    'WebGL2RenderingContext.getTexParameter': () => null,
    'WebGL2RenderingContext.getUniform': () => null,
    'WebGL2RenderingContext.getAttachedShaders': () => [],
    'WebGL2RenderingContext.getFramebufferAttachmentParameter': () => null,
    'WebGL2RenderingContext.getRenderbufferParameter': () => null,
    'HTMLMediaElement.canPlayType': (brand, [t]) => { const s = String(t || '').toLowerCase().replace(/\s+/g, ''); if (/^audio\/(mpeg|mp3)(;|$)/.test(s)) return 'probably'; if (/^audio\/(wav|wave|x-wav)(;|$)/.test(s)) return 'probably'; if (/^audio\/(x-m4a|m4a)(;|$)/.test(s)) return 'maybe'; if (/^audio\/(aac|mp4;codecs="?mp4a|mp4)/.test(s)) return /codecs/.test(s) ? 'probably' : 'maybe'; if (/^audio\/(ogg|webm|flac)/.test(s)) return /codecs="?(vorbis|opus|flac)/.test(s) ? 'probably' : 'maybe'; if (/^video\/mp4/.test(s)) return /codecs/.test(s) ? 'probably' : 'maybe'; if (/^video\/(webm|ogg)/.test(s)) return /codecs/.test(s) ? 'probably' : 'maybe'; if (/mp4|mpeg4|avc1|h264|aac|mp4a/.test(s)) return 'probably'; if (/webm|vp8|vp9|av1|opus|vorbis/.test(s)) return 'maybe'; return ''; },
    'MediaCapabilities.decodingInfo': () => ({ supported: true, smooth: true, powerEfficient: true }),
    'MediaCapabilities.encodingInfo': () => ({ supported: true, smooth: true, powerEfficient: true }),
    'NodeList.forEach': function (brand, [cb, thisArg]) { const items = brand.items || []; items.forEach((v, i) => { try { cb && cb.call(thisArg, v, i, this); } catch (e) {} }); },
    'NodeList.values': function (brand) { const items = brand.items || []; return items[Symbol.iterator](); },
    'NodeList.entries': function (brand) { const items = brand.items || []; return items.entries ? items.entries() : [][Symbol.iterator](); },
    'NodeList.keys': function (brand) { const items = brand.items || []; return items.keys ? items.keys() : [][Symbol.iterator](); },
    'OffscreenCanvas.getContext': (brand, [type, attrs]) => makeGLContext(null, brand, String(type), true, attrs),
    'OffscreenCanvasRenderingContext2D.fillText': () => {},
    'OffscreenCanvasRenderingContext2D.measureText': (brand, [text]) => create('TextMetrics', { width: { t: 'n', v: fontTextWidth(brand.over && brand.over.font, text) } }),
    'TextDecoder.decode': (brand, [input]) => {
      if (input == null) return '';
      const bytes = input instanceof ArrayBuffer ? new Uint8Array(input)
        : ArrayBuffer.isView(input) ? new Uint8Array(input.buffer, input.byteOffset, input.byteLength)
        : new Uint8Array(0);
      if (host.textDecode) return host.textDecode(bytes);
      // real TextDecoder('utf-8') is lossy: malformed byte sequences become
      // U+FFFD instead of throwing — mirror that or binary payloads kill callers.
      let out = '';
      const n = bytes.length;
      for (let i = 0; i < n; i++) {
        const b = bytes[i];
        if (b < 0x80) { out += String.fromCharCode(b); continue; }
        let len = 0, cp = 0;
        if (b >= 0xc2 && b <= 0xdf) { len = 1; cp = b & 0x1f; }
        else if (b >= 0xe0 && b <= 0xef) { len = 2; cp = b & 0x0f; }
        else if (b >= 0xf0 && b <= 0xf4) { len = 3; cp = b & 0x07; }
        else { out += '�'; continue; }
        let ok = i + len < n;
        if (ok) for (let j = 1; j <= len; j++) {
          const c = bytes[i + j];
          if (c >= 0x80 && c <= 0xbf) cp = (cp << 6) | (c & 0x3f);
          else { ok = false; break; }
        }
        if (!ok || cp > 0x10ffff || (cp >= 0xd800 && cp <= 0xdfff)) { out += '�'; continue; }
        out += String.fromCodePoint(cp);
        i += len;
      }
      return out;
    },
    'TextEncoder.encode': (brand, [s]) => {
      const u = unescape(encodeURIComponent(String(s ?? '')));
      const arr = new Uint8Array(u.length);
      for (let i = 0; i < u.length; i++) arr[i] = u.charCodeAt(i);
      return arr;
    },
    'Crypto.getRandomValues': (brand, [arr]) => {
      if (host.getRandomValues) return host.getRandomValues(arr);
      // 逐字节填满：只给 Uint32Array 的每个元素写 0..255 会让高位恒 0，
      // forter 生成的设备号就成了 "67000000..." 的位图（一眼假）。
      const bpe = arr.BYTES_PER_ELEMENT || 1;
      const view = new Uint8Array(arr.buffer || arr, arr.byteOffset || 0, arr.length * bpe);
      for (let i = 0; i < view.length; i++) view[i] = Math.floor(Math.random() * 256);
      return arr;
    },
    'Crypto.randomUUID': () => {
      if (host.randomUUID) return host.randomUUID();
      return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, c => {
        const r = (Math.random() * 16) | 0;
        return (c === 'x' ? r : (r & 3) | 8).toString(16);
      });
    },
    'SubtleCrypto.importKey': (brand, args) => {
      // 保留原始 key 字节，AES-GCM 加解密要真正用 it
      const keyData = args && args[1];
      const bytes = keyData instanceof ArrayBuffer ? new Uint8Array(keyData)
        : ArrayBuffer.isView(keyData) ? new Uint8Array(keyData.buffer, keyData.byteOffset, keyData.byteLength)
        : new Uint8Array(0);
      const key = create('CryptoKey');
      try { Object.defineProperty(key, '__raw', { value: bytes, configurable: true, enumerable: false }); } catch (_) { key.__raw = bytes; }
      try { Object.defineProperty(key, '__alg', { value: (args && args[2]) || null, configurable: true, enumerable: false }); } catch (_) {}
      try { globalThis.__fortLog('subtle.importKey len=' + bytes.length + ' alg=' + JSON.stringify(args && args[2])); } catch (_) {}
      return Promise.resolve(key);
    },
    'SubtleCrypto.digest': (brand, [algo, data]) => {
      if (!host.subtleDigest) return Promise.resolve(new ArrayBuffer(0));
      const bytes = data instanceof ArrayBuffer ? new Uint8Array(data)
        : ArrayBuffer.isView(data) ? new Uint8Array(data.buffer, data.byteOffset, data.byteLength)
        : new Uint8Array(0);
      let hex = '';
      for (let i = 0; i < bytes.length; i++) hex += ('0' + bytes[i].toString(16)).slice(-2);
      try {
        const out = host.subtleDigest(String(typeof algo === 'string' ? algo : (algo && algo.name) || 'SHA-256'), hex);
        if (typeof out === 'string') {
          const buf = new Uint8Array(out.length / 2);
          for (let i = 0; i < buf.length; i++) buf[i] = parseInt(out.substr(i * 2, 2), 16);
          return Promise.resolve(buf.buffer);
        }
      } catch (e) {
        try { globalThis.__fortLog('subtle.digest err ' + String(e).slice(0, 200)); } catch (_) {}
      }
      return Promise.resolve(new ArrayBuffer(0));
    },
    'SubtleCrypto.sign': () => Promise.resolve(new ArrayBuffer(32)),
    'SubtleCrypto.verify': () => Promise.resolve(true),
    'SubtleCrypto.encrypt': (brand, [algo, key, data]) => {
      try {
        const toHex = (u8) => { let s = ''; for (let i = 0; i < u8.length; i++) s += ('0' + u8[i].toString(16)).slice(-2); return s; };
        const toBytes = (v) => v instanceof ArrayBuffer ? new Uint8Array(v)
          : ArrayBuffer.isView(v) ? new Uint8Array(v.buffer, v.byteOffset, v.byteLength) : new Uint8Array(0);
        const iv = toBytes(algo && (algo.iv || algo.ivBytes));
        const kb = key && key.__raw;
        if (host.aesGcmEncrypt && kb && iv.length) {
          const out = host.aesGcmEncrypt(toHex(kb), toHex(iv), toHex(toBytes(data)));
          const bytes = new Uint8Array(out.length / 2);
          for (let i = 0; i < bytes.length; i++) bytes[i] = parseInt(out.substr(i * 2, 2), 16);
          return Promise.resolve(bytes.buffer);
        }
      } catch (_) {}
      return Promise.resolve(new ArrayBuffer(64));
    },
    'SubtleCrypto.decrypt': (brand, [algo, key, data]) => {
      try {
        const toHex = (u8) => { let s = ''; for (let i = 0; i < u8.length; i++) s += ('0' + u8[i].toString(16)).slice(-2); return s; };
        const toBytes = (v) => v instanceof ArrayBuffer ? new Uint8Array(v)
          : ArrayBuffer.isView(v) ? new Uint8Array(v.buffer, v.byteOffset, v.byteLength) : new Uint8Array(0);
        const iv = toBytes(algo && (algo.iv || algo.ivBytes));
        const kb = key && key.__raw;
        if (host.aesGcmDecrypt && kb && kb.length && iv.length) {
          try { globalThis.__fortLog('subtle.decrypt call keyLen=' + kb.length + ' ivLen=' + iv.length + ' dataLen=' + toBytes(data).length); } catch (_) {}
          const out = host.aesGcmDecrypt(toHex(kb), toHex(iv), toHex(toBytes(data)));
          const bytes = new Uint8Array(out.length / 2);
          for (let i = 0; i < bytes.length; i++) bytes[i] = parseInt(out.substr(i * 2, 2), 16);
          try { globalThis.__fortLog('subtle.decrypt ok outLen=' + bytes.length); } catch (_) {}
          return Promise.resolve(bytes.buffer);
        }
      } catch (e) {
        try { globalThis.__fortLog('subtle.decrypt err ' + String(e).slice(0, 200)); } catch (_) {}
      }
      return Promise.resolve(new ArrayBuffer(64));
    },
    'SubtleCrypto.deriveBits': () => Promise.resolve(new ArrayBuffer(32)),
    'SubtleCrypto.deriveKey': () => Promise.resolve(create('CryptoKey')),
    'SubtleCrypto.generateKey': () => Promise.resolve(create('CryptoKey')),
    'SubtleCrypto.exportKey': () => Promise.resolve({}),
    'Worker.postMessage': () => {},
    'Worker.terminate': () => {},
    'MessagePort.postMessage': () => {},
    'MessagePort.start': () => {},
    'MessagePort.close': () => {},
    'BroadcastChannel.postMessage': () => {},
    'BroadcastChannel.close': () => {},
    'FontFace.load': () => Promise.resolve(create('FontFace')),
    'FontFaceSet.check': () => true,
    'FontFaceSet.forEach': (brand, [cb]) => {},
    'MutationObserver.observe': () => {},
    'MutationObserver.disconnect': () => {},
    'MutationObserver.takeRecords': () => [],
    'PerformanceObserver.observe': () => {},
    'PerformanceObserver.disconnect': () => {},
    'PerformanceObserver.takeRecords': () => [],
    'ResizeObserver.observe': () => {},
    'ResizeObserver.disconnect': () => {},
    'HTMLMediaElement.play': () => Promise.resolve(),
    'HTMLMediaElement.pause': () => {},
    'MediaRecorder.start': () => {},
    'MediaRecorder.stop': () => {},
    'DataTransfer.setData': () => {},
    'DataTransfer.getData': () => '',
    'Element.getAnimations': () => [],
    'Document.getAnimations': () => [],
    'Element.animate': () => create('Animation'),
    'Element.attachShadow': function () { return create('ShadowRoot'); },
    'HTMLOrForeignElement.focus': () => {},
    'HTMLOrForeignElement.blur': () => {},
    'Element.scrollIntoView': () => {},
    'Window.scrollTo': () => {},
    'Window.scroll': () => {},
    'Window.scrollBy': () => {},
    'Window.print': () => {},
    'Window.open': () => null,
    'Window.postMessage': () => {},
    'Window.getSelection': () => create('Selection'),
    'Document.getSelection': () => create('Selection'),
    'Document.execCommand': () => false,
    'Document.hasFocus': () => true,
    'Document.hasStorageAccess': () => Promise.resolve(true),
    'Document.requestStorageAccess': () => Promise.resolve(),
    'Navigator.locks': () => undefined,
    'LockManager.request': () => Promise.resolve(),
    'LockManager.query': () => Promise.resolve({ held: [], pending: [] }),
    'ScreenOrientation.lock': () => Promise.resolve(),
    'ScreenOrientation.unlock': () => {},
    'History.pushState': () => {},
    'History.replaceState': () => {},
    'History.back': () => {},
    'History.forward': () => {},
    'History.go': () => {},
    'Location.assign': () => {},
    'Location.replace': () => {},
    'Location.reload': () => {},
    'WakeLock.request': () => Promise.resolve(create('WakeLockSentinel')),
    'Clipboard.readText': () => Promise.resolve(''),
    'Clipboard.writeText': () => Promise.resolve(),
    'Clipboard.read': () => Promise.resolve(create('ClipboardItem')),
    'Clipboard.write': () => Promise.resolve(),
    'ShareData.share': () => Promise.resolve(),
    'Navigator.share': () => Promise.resolve(),
    'Navigator.canShare': () => false,
    'Navigator.requestMediaKeySystemAccess': () => Promise.reject(new g.DOMException('Not supported', 'NotSupportedError')),
    'Navigator.registerProtocolHandler': () => {},
    'Navigator.unregisterProtocolHandler': () => {},
    'Navigator.setAppBadge': () => Promise.resolve(),
    'Navigator.clearAppBadge': () => Promise.resolve(),
    'Navigator.vibrate': () => false,
    'Navigator.getBattery': () => Promise.resolve({ level: 1, charging: true, chargingTime: 0, dischargingTime: Infinity, addEventListener() {}, removeEventListener() {} }),
    'Navigator.requestIdleCallback': (brand, [cb]) => host.setTimeout(() => cb({ didTimeout: false, timeRemaining: () => 4 }), 0),
    'IdleDetector.start': () => Promise.resolve(),
    'Element.releasePointerCapture': () => {},
    'Element.setPointerCapture': () => {},
    'Element.hasPointerCapture': () => false,
    'Element.requestFullscreen': () => Promise.resolve(),
    'Document.exitFullscreen': () => Promise.resolve(),
    'Element.requestPointerLock': () => {},
    'Document.exitPointerLock': () => {},
    'Window.showModalDialog': () => undefined,
    'Window.showOpenFilePicker': () => Promise.reject(new Error('aborted')),
    'Window.showSaveFilePicker': () => Promise.reject(new Error('aborted')),
    'Window.showDirectoryPicker': () => Promise.reject(new Error('aborted')),
    'IDBFactory.open': () => create('IDBOpenDBRequest'),
    'IDBFactory.deleteDatabase': () => create('IDBOpenDBRequest'),
    'IDBFactory.databases': () => Promise.resolve([]),
    'IDBFactory.cmp': () => 0,
    'Document.createElement': function (brand, [name]) { return elementFor(this, name); },
    'Document.createElementNS': function (brand, [, name]) { return elementFor(this, name); },
    'Document.createTextNode': function (brand, [data]) { const node = create('Text'); brandFor(node).over.data = String(data); brandFor(node).over.textContent = String(data); brandFor(node).over.nodeValue = String(data); brandFor(node).document = this; return node; },
    'Document.createComment': function (brand, [data]) { const node = create('Comment'); brandFor(node).over.data = String(data); brandFor(node).document = this; return node; },
    'Document.createDocumentFragment': function () { const node = create('DocumentFragment'); brandFor(node).document = this; return node; },
    'Document.createEvent': (brand, [type]) => {
      const iface = eventInterfaces[String(type).toLowerCase()];
      if (!iface || !protos[iface]) throw new g.DOMException('Operation is not supported', 'NotSupportedError');
      const event = create(iface);
      brandFor(event).over.timeStamp = g.performance ? g.performance.now() : 0;
      return event;
    },
    'Document.createRange': () => create('Range'),
    'Document.getElementById': function (brand, [id]) { let found = null; walk(this, node => { if (isElement(node) && attribute(brandFor(node), 'id') === String(id)) { found = node; return true; } }); return found; },
    'Document.getElementsByTagName': function (brand, args) { return methods['Element.getElementsByTagName'].call(this, brand, args); },
    'Document.getElementsByClassName': function (brand, args) { return methods['Element.getElementsByClassName'].call(this, brand, args); },
    'Document.querySelector': function (brand, args) { return methods['Element.querySelector'].call(this, brand, args); },
    'Document.querySelectorAll': function (brand, args) { return methods['Element.querySelectorAll'].call(this, brand, args); },
    'Document.hasFocus': () => Boolean(profile.hasFocus),
    'Event.initEvent': (brand, [type, bubbles, cancelable]) => { brand.over.type = String(type); brand.over.bubbles = Boolean(bubbles); brand.over.cancelable = Boolean(cancelable); },
    'UIEvent.initUIEvent': (brand, [type, bubbles, cancelable, view, detail]) => { Object.assign(brand.over, { type: String(type), bubbles: Boolean(bubbles), cancelable: Boolean(cancelable), view: view === undefined ? null : view, detail: Number(detail) || 0 }); },
    'MouseEvent.initMouseEvent': (brand, args) => {
      const names = ['type', 'bubbles', 'cancelable', 'view', 'detail', 'screenX', 'screenY', 'clientX', 'clientY', 'ctrlKey', 'altKey', 'shiftKey', 'metaKey', 'button', 'relatedTarget'];
      names.forEach((name, index) => { if (index < args.length) brand.over[name] = coerceLike(brand.values[name], args[index]); });
    },
    'Event.preventDefault': brand => { if (readValue(null, brand, 'cancelable')) brand.over.defaultPrevented = true; },
    'Event.stopPropagation': brand => { brand.stop = true; },
    'Event.stopImmediatePropagation': brand => { brand.stop = true; brand.stopImmediate = true; },
    'Event.composedPath': () => [],
    'Storage.getItem': (brand, args) => { requireArguments('Storage.getItem', args, 1); const area = storageArea(brand); const key = domString(args[0]); storageTable(area); return area.items.has(key) ? area.items.get(key) : null; },
    'Storage.setItem': (brand, args) => { requireArguments('Storage.setItem', args, 2); storageSet(storageArea(brand), domString(args[0]), domString(args[1])); },
    'Storage.removeItem': (brand, args) => { requireArguments('Storage.removeItem', args, 1); storageRemove(storageArea(brand), domString(args[0])); },
    'Storage.key': (brand, args) => { requireArguments('Storage.key', args, 1); const keys = storageKeys(storageArea(brand)); const index = args[0] >>> 0; return index < keys.length ? keys[index] : null; },
    'Storage.clear': brand => { const area = storageArea(brand); storageTable(area); area.items.clear(); area.table = keyTable(3); },
    'Location.toString': function (brand) { return readValue(this, brand, 'href'); },
    'Location.valueOf': function () { return this; },
    'Location.assign': () => {},
    'Location.replace': () => {},
    'Location.reload': () => {},
    'Permissions.query': (brand, [descriptor]) => { const status = create('PermissionStatus'); brandFor(status).over.name = String(descriptor && descriptor.name); brandFor(status).over.state = 'prompt'; return Promise.resolve(status); },
    'Navigator.javaEnabled': () => false,
    'Navigator.taintEnabled': () => false,
    'Navigator.getGamepads': () => [],
    'Navigator.sendBeacon': () => true,
    'Performance.now': () => host.performanceNow(),
    'Performance.toJSON': () => ({ timeOrigin: host.timeOrigin }),
    'Performance.getEntries': () => navigationEntries(),
    'Performance.getEntriesByType': (brand, [type]) => String(type) === 'navigation' ? navigationEntries() : [],
    'Performance.getEntriesByName': (brand, [name]) => navigationEntries().filter(entry => readValue(entry, brandFor(entry), 'name') === String(name)),
    'HTMLCanvasElement.getContext': function (brand, [type, attrs]) { return makeGLContext(this, brand, String(type), false, attrs); },
    'Window.getComputedStyle': () => create('CSSStyleProperties', (shape.singletonsComputed || {}).values || shape.defaults.CSSStyleProperties),
    'Window.matchMedia': (brand, [query]) => {
      const list = create('MediaQueryList');
      const text = String(query);
      const known = (shape.mediaQueries || {})[text];
      Object.assign(brandFor(list).over, { media: Array.isArray(known) ? known[1] : text, matches: Array.isArray(known) ? Boolean(realmName === 'top' ? known[0] : known[2]) : mediaMatches(text) });
      return list;
    },
    'Window.getSelection': () => api.singleton('selection') || create('Selection'),
    'Window.requestAnimationFrame': (brand, [callback]) => {
      const frame = 1000 / 60;
      const now = host.performanceNow();
      const next = Math.floor((now - 0.66) / frame) * frame + 0.66 + frame;
      return host.setTimeout(() => callback(Math.round(next * 100) / 100), Math.max(0, Math.ceil(next - now)));
    },
    'Window.cancelAnimationFrame': (brand, [id]) => host.clearTimeout(id),
    'Window.postMessage': () => {},
    'Window.structuredClone': (brand, [value]) => value,
    'TrustedTypePolicyFactory.createPolicy': (brand, [name, rules]) => { const policy = create('TrustedTypePolicy'); brandFor(policy).rules = rules || {}; brandFor(policy).over.name = String(name); return policy; },
    'TrustedTypePolicyFactory.isHTML': (brand, [value]) => Boolean(value && brandFor(value) && brandFor(value).iface === 'TrustedHTML'),
    'TrustedTypePolicyFactory.isScript': (brand, [value]) => Boolean(value && brandFor(value) && brandFor(value).iface === 'TrustedScript'),
    'TrustedTypePolicyFactory.isScriptURL': (brand, [value]) => Boolean(value && brandFor(value) && brandFor(value).iface === 'TrustedScriptURL'),
    'TrustedTypePolicy.createHTML': (brand, args) => trusted(brand, 'createHTML', 'TrustedHTML', args),
    'TrustedTypePolicy.createScript': (brand, args) => trusted(brand, 'createScript', 'TrustedScript', args),
    'TrustedTypePolicy.createScriptURL': (brand, args) => trusted(brand, 'createScriptURL', 'TrustedScriptURL', args),
    'TrustedHTML.toString': brand => brand.text === undefined ? '' : brand.text,
    'TrustedHTML.toJSON': brand => brand.text,
    'TrustedScript.toString': brand => brand.text,
    'TrustedScript.toJSON': brand => brand.text,
    'TrustedScriptURL.toString': brand => brand.text,
    'TrustedScriptURL.toJSON': brand => brand.text,
    'Window.focus': () => {},
    'Window.blur': () => {},
    // URL 实例方法 — fpjs 用 new URL().toString() 拼 endpoint
    'URL.toString': brand => String((brand.over && brand.over.href) || ''),
    'URL.toJSON': brand => String((brand.over && brand.over.href) || ''),
    'URL.canParse': (brand, [u, b]) => { try { return !!parseURLParts(u, b); } catch (_) { return false; } },
    'URL.parse': (brand, [u, b]) => { try { const o = create('URL'); Object.assign(brandFor(o).over, parseURLParts(u, b)); return o; } catch (_) { return null; } },
    // fpjs 用 importNode 克隆 iframe 文档做请求容器
    'Document.importNode': function (brand, [node, deep]) {
      try {
        const nb = brandFor(node);
        if (!nb) return node;
        const clone = create(nb.iface, nb.values);
        Object.assign(brandFor(clone), { tag: nb.tag, document: this, attrs: nb.attrs ? new Map(nb.attrs) : null });
        if (deep) { for (const ch of childrenOf(nb)) { try { const cc = methods['Document.importNode'].call(this, brand, [ch, true]); if (cc) insert(clone, cc, null); } catch (_) {} } }
        return clone;
      } catch (_) { return node; }
    },
    'DocumentFragment.append': function (brand, nodes) { for (const node of nodes) insert(this, typeof node === 'string' ? api.singleton('document').createTextNode(node) : node, null); },
    'Document.adoptNode': (brand, [node]) => node,
    'StorageManager.estimate': () => Promise.resolve({ quota: 2147483648, usage: 0 }),
    'PublicKeyCredential.getClientCapabilities': () => Promise.resolve({}),
    // iframe realm 里 window.fetch/XMLHttpRequest 走 shape 方法表 — 委托到 shim 装的全局实现
    'Window.fetch': (brand, args) => globalThis.fetch.apply(globalThis, args || []),
    'Window.XMLHttpRequest': (brand, args) => { const X = globalThis.XMLHttpRequest; return X ? new X() : undefined; },
    'Window.open': () => null,
  });
  // URL 解析:支持绝对 URL 和相对 URL(相对时用 base 或 document 地址)
  const parseURLParts = (raw, base) => {
    let text = String(raw).trim();
    let m = /^([a-zA-Z][a-zA-Z0-9+.-]*):(.*)$/.exec(text);
    let scheme = '';
    if (m) { scheme = m[1].toLowerCase() + ':'; text = m[2]; }
    else if (base !== undefined && base !== null) {
      const b = parseURLParts(base);
      if (text.startsWith('//')) return Object.assign(b, { href: b.protocol + text });
      // 拼 path:目录 + 相对路径
      let dir = b.pathname;
      if (!text.startsWith('/')) { const i = dir.lastIndexOf('/'); dir = i >= 0 ? dir.slice(0, i + 1) : '/'; }
      const full = text.startsWith('/') ? text : dir + text;
      const o = Object.assign({}, b, { href: b.origin + full });
      const mm = /^([^?#]*)?(?:\?([^#]*))?(?:#(.*))?$/.exec(full);
      o.pathname = mm[1] || '/'; o.search = mm[2] ? '?' + mm[2] : ''; o.hash = mm[3] ? '#' + mm[3] : '';
      o.href = o.origin + o.pathname + o.search + o.hash;
      return o;
    } else {
      throw new TypeError('URL constructor: ' + raw + ' is not a valid URL.');
    }
    if (text.startsWith('//')) text = text.slice(2);
    let authority = text, rest = '';
    const ai = text.search(/[/?#]/);
    if (ai >= 0) { authority = text.slice(0, ai); rest = text.slice(ai); }
    let host = authority, port = '';
    const pm = /:(\d+)$/.exec(authority);
    if (pm) { host = authority.slice(0, pm.index); port = pm[1]; }
    const mrp = /^([^?#]*)?(?:\?([^#]*))?(?:#(.*))?$/.exec(rest);
    const pathname = mrp[1] || '/';
    const search = mrp[2] ? '?' + mrp[2] : '';
    const hash = mrp[3] ? '#' + mrp[3] : '';
    const origin = scheme + '//' + host + (port ? ':' + port : '');
    return {
      href: origin + pathname + search + hash,
      protocol: scheme, host: host + (port ? ':' + port : ''), hostname: host, port,
      pathname, search, hash, origin,
      username: '', password: '',
    };
  };
  Object.assign(constructors, {
    URL: ([u, base]) => {
      if (u === undefined) throw new TypeError('URL constructor: At least 1 argument required, but only 0 passed');
      const object = create('URL');
      Object.assign(brandFor(object).over, parseURLParts(u, base));
      return object;
    },
    Event: ([type, init]) => { if (type === undefined) throw new TypeError('Event constructor: At least 1 argument required, but only 0 passed'); return eventInit(create('Event'), type, init); },
    CustomEvent: ([type, init]) => { if (type === undefined) throw new TypeError('CustomEvent constructor: At least 1 argument required, but only 0 passed'); return eventInit(create('CustomEvent'), type, init); },
    UIEvent: ([type, init]) => { if (type === undefined) throw new TypeError('UIEvent constructor: At least 1 argument required, but only 0 passed'); return eventInit(create('UIEvent'), type, init); },
    MouseEvent: ([type, init]) => { if (type === undefined) throw new TypeError('MouseEvent constructor: At least 1 argument required, but only 0 passed'); return eventInit(create('MouseEvent'), type, init); },
    KeyboardEvent: ([type, init]) => { if (type === undefined) throw new TypeError('KeyboardEvent constructor: At least 1 argument required, but only 0 passed'); return eventInit(create('KeyboardEvent'), type, init); },
    FocusEvent: ([type, init]) => { if (type === undefined) throw new TypeError('FocusEvent constructor: At least 1 argument required, but only 0 passed'); return eventInit(create('FocusEvent'), type, init); },
    HTMLImageElement: () => { const element = elementFor(api.singleton('document'), 'img'); return element; },
    Image: () => elementFor(api.singleton('document'), 'img'),
    IntersectionObserver: ([callback, options]) => {
      if (callback === undefined) throw new TypeError('IntersectionObserver constructor: At least 1 argument required, but only 0 passed');
      if (typeof callback !== 'function') throw new TypeError('IntersectionObserver constructor: Argument 1 is not callable.');
      const observer = create('IntersectionObserver');
      const brand = brandFor(observer);
      Object.assign(brand, { callback, targets: [] });
      Object.assign(brand.over, { root: options && options.root !== undefined ? options.root : null, rootMargin: '0px 0px 0px 0px', scrollMargin: '0px 0px 0px 0px', thresholds: Object.freeze([0]) });
      return observer;
    },
    Audio: () => elementFor(api.singleton('document'), 'audio'),
    Option: () => elementFor(api.singleton('document'), 'option'),
    // MessageChannel —— game bootstrap 用它做 frame↔game 内部通信,
    // 被挡 → bootstrap 直接抛 Illegal constructor,整个 game 起不来
    MessageChannel: () => {
      const channel = create('MessageChannel');
      const p1 = create('MessagePort'), p2 = create('MessagePort');
      const wire = (src, dst) => {
        const b = brandFor(src);
        b.peer = dst;
        Object.assign(b.over, { onmessage: null, onmessageerror: null });
        const brand2 = brandFor(dst);
        // postMessage 投递对端:真实语义是异步 —— 用 setTimeout
        try {
          src.postMessage = function (d) {
            setTimeout(() => {
              try {
                const ev = new Event('message'); ev.data = d; ev.target = dst; ev.source = dst;
                if (typeof brand2.over.onmessage === 'function') brand2.over.onmessage.call(dst, ev);
                dst.dispatchEvent && dst.dispatchEvent(ev);
              } catch (_) {}
            }, 0);
          };
        } catch (_) {}
      };
      wire(p1, p2); wire(p2, p1);
      Object.assign(brandFor(channel).over, { port1: p1, port2: p2 });
      return channel;
    },
    MessagePort: () => { try { return create('MessagePort'); } catch (_) { return {}; } },
    // OfflineAudioContext —— arkose/游戏用它算 audio_fingerprint
    OfflineAudioContext: (args) => {
      const mk = (n) => { try { return create(n); } catch (_) { return {}; } };
      const node = (n) => { const o = mk(n); o.connect = () => {}; o.disconnect = () => {}; o.start = () => {}; o.stop = () => {}; return o; };
      const ctx = create('OfflineAudioContext');
      const [ch, len, rate] = args || [1, 44100, 44100];
      Object.assign(brandFor(ctx).over, {
        length: len || 0, sampleRate: rate || 44100, state: 'suspended',
        destination: {}, currentTime: 0, baseLatency: 0, outputLatency: 0,
      });
      const buf = () => {
        const b = mk('AudioBuffer');
        // 每次会话随机相位/幅度 + 微噪声：真实设备的音频指纹是硬件相关且
        // 稳定的，不同设备必然不同。之前是完全确定性波形，所有“设备”算出
        // 同一个哈希，forter 的音频项会直接判 nf（评级 a=nf）。
        const phase = Math.random() * Math.PI * 2;
        // 真实 Chrome 音频指纹采样值在 3e-5 量级（静音振荡器经压缩器），
        // 不是 0.8 满幅；幅度错了 forter 会判该项无效（a=nf）。
        const amp = 3.05e-5 * (0.98 + Math.random() * 0.04);
        b.getChannelData = (c) => {
          const d = new Float32Array(len || 0);
          const r = rate || 44100;
          for (let i = 0; i < d.length; i++) {
            const t = i / r;
            const ph = (t * 10000 + phase) % 1;
            const tri = ph < 0.25 ? ph * 4 : ph < 0.75 ? 2 - ph * 4 : ph * 4 - 4;
            d[i] = tri * Math.exp(-t * 1.35) * amp;
          }
          return d;
        };
        b.copyFromChannel = () => {}; b.copyToChannel = () => {};
        b.duration = (len || 0) / (rate || 44100); b.length = len || 0; b.numberOfChannels = ch || 1; b.sampleRate = rate || 44100;
        return b;
      };
      ctx.startRendering = () => Promise.resolve(buf());
      ctx.createBuffer = () => buf();
      for (const [fn, n] of [['createGain', 'GainNode'], ['createOscillator', 'OscillatorNode'], ['createAnalyser', 'AnalyserNode'], ['createDynamicsCompressor', 'DynamicsCompressorNode'], ['createBiquadFilter', 'BiquadFilterNode'], ['createScriptProcessor', 'ScriptProcessorNode'], ['createBufferSource', 'AudioBufferSourceNode']]) ctx[fn] = () => node(n);
      return ctx;
    },
    AudioContext: (args) => {
      const mk = (n) => { try { return create(n); } catch (_) { return {}; } };
      const node = (n) => { const o = mk(n); o.connect = () => {}; o.disconnect = () => {}; o.start = () => {}; o.stop = () => {}; return o; };
      const ctx = create('AudioContext');
      Object.assign(brandFor(ctx).over, {
        sampleRate: 44100, state: 'running', currentTime: 0,
        baseLatency: 0, outputLatency: 0, destination: {},
      });
      for (const [fn, n] of [['createOscillator', 'OscillatorNode'], ['createDynamicsCompressor', 'DynamicsCompressorNode'], ['createGain', 'GainNode'], ['createAnalyser', 'AnalyserNode']]) ctx[fn] = () => node(n);
      ctx.resume = () => Promise.resolve();
      ctx.suspend = () => Promise.resolve();
      ctx.close = () => Promise.resolve();
      return ctx;
    },
  });
  const iteratorPrototype = Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]()));
  const intrinsicPaths = {
    '%TypedArray%': () => Object.getPrototypeOf(g.Int8Array),
    '%TypedArray%.prototype': () => Object.getPrototypeOf(g.Int8Array.prototype),
    '%IteratorPrototype%': () => iteratorPrototype,
    '%ArrayIteratorPrototype%': () => Object.getPrototypeOf([][Symbol.iterator]()),
    '%MapIteratorPrototype%': () => Object.getPrototypeOf(new Map()[Symbol.iterator]()),
    '%SetIteratorPrototype%': () => Object.getPrototypeOf(new Set()[Symbol.iterator]()),
    '%StringIteratorPrototype%': () => Object.getPrototypeOf(''[Symbol.iterator]()),
    '%RegExpStringIteratorPrototype%': () => Object.getPrototypeOf(/a/g[Symbol.matchAll]('')),
    '%GeneratorFunction%': () => Object.getPrototypeOf(function* () {}).constructor,
    '%GeneratorFunction.prototype%': () => Object.getPrototypeOf(function* () {}),
    '%GeneratorPrototype%': () => Object.getPrototypeOf(function* () {}).prototype,
    '%AsyncFunction%': () => Object.getPrototypeOf(async function () {}).constructor,
    '%AsyncFunction.prototype%': () => Object.getPrototypeOf(async function () {}),
  };
  const resolveBuiltinPath = path => {
    if (intrinsicPaths[path]) { try { return intrinsicPaths[path](); } catch (e) { return undefined; } }
    let object = g;
    for (const part of path.split('.')) {
      if (object === undefined || object === null) return undefined;
      const descriptor = Object.getOwnPropertyDescriptor(object, part);
      object = descriptor && 'value' in descriptor ? descriptor.value : undefined;
    }
    return object;
  };
  const requireObjectCoercible = (value, name) => { if (value === undefined || value === null) throw new TypeError('String.prototype.' + name + ' called on null or undefined'); return value; };
  const htmlMethod = (name, tag, attribute) => function (value) {
    const text = String(requireObjectCoercible(this, name));
    return '<' + tag + (attribute ? ' ' + attribute + '="' + String(value).replace(/"/g, '&quot;') + '"' : '') + '>' + text + '</' + tag + '>';
  };
  const loneSurrogate = (text, index) => {
    const code = text.charCodeAt(index);
    if (code >= 0xD800 && code <= 0xDBFF) { const next = text.charCodeAt(index + 1); return next >= 0xDC00 && next <= 0xDFFF ? 0 : 1; }
    return code >= 0xDC00 && code <= 0xDFFF ? 1 : -1;
  };
  const float16Round = value => {
    const number = Number(value);
    if (!Number.isFinite(number) || number === 0) return number;
    const sign = number < 0 ? -1 : 1;
    const magnitude = Math.abs(number);
    const exponent = Math.max(Math.floor(Math.log2(magnitude)), -14);
    const quantum = Math.pow(2, exponent - 10);
    const scaled = magnitude / quantum;
    let rounded = Math.floor(scaled);
    const remainder = scaled - rounded;
    if (remainder > 0.5 || (remainder === 0.5 && rounded % 2 === 1)) rounded++;
    const result = rounded * quantum;
    return sign * (result > 65504 ? Infinity : result);
  };
  const setLike = other => ({ size: Number(other.size), has: value => other.has(value), keys: () => other.keys() });
  const builtinImplementations = {
    'String.prototype.anchor': htmlMethod('anchor', 'a', 'name'),
    'String.prototype.big': htmlMethod('big', 'big'),
    'String.prototype.blink': htmlMethod('blink', 'blink'),
    'String.prototype.bold': htmlMethod('bold', 'b'),
    'String.prototype.fixed': htmlMethod('fixed', 'tt'),
    'String.prototype.fontcolor': htmlMethod('fontcolor', 'font', 'color'),
    'String.prototype.fontsize': htmlMethod('fontsize', 'font', 'size'),
    'String.prototype.italics': htmlMethod('italics', 'i'),
    'String.prototype.link': htmlMethod('link', 'a', 'href'),
    'String.prototype.small': htmlMethod('small', 'small'),
    'String.prototype.strike': htmlMethod('strike', 'strike'),
    'String.prototype.sub': htmlMethod('sub', 'sub'),
    'String.prototype.sup': htmlMethod('sup', 'sup'),
    'String.prototype.isWellFormed': function () {
      const text = String(requireObjectCoercible(this, 'isWellFormed'));
      for (let index = 0; index < text.length; index++) { const kind = loneSurrogate(text, index); if (kind === 1) return false; if (kind === 0) index++; }
      return true;
    },
    'String.prototype.toWellFormed': function () {
      const text = String(requireObjectCoercible(this, 'toWellFormed'));
      let output = '';
      for (let index = 0; index < text.length; index++) {
        const kind = loneSurrogate(text, index);
        if (kind === 1) { output += '�'; continue; }
        if (kind === 0) { output += text[index] + text[index + 1]; index++; continue; }
        output += text[index];
      }
      return output;
    },
    'Date.prototype.getYear': function () { const year = Date.prototype.getFullYear.call(this); return Number.isNaN(year) ? NaN : year - 1900; },
    'Date.prototype.setYear': function (value) { let year = Number(value); if (Number.isNaN(year)) return Date.prototype.setTime.call(this, NaN); year = Math.trunc(year); if (year >= 0 && year <= 99) year += 1900; if (Number.isNaN(Date.prototype.getTime.call(this))) Date.prototype.setTime.call(this, 0); return Date.prototype.setFullYear.call(this, year); },
    'Date.prototype.toGMTString': Date.prototype.toUTCString,
    'Object.prototype.__defineGetter__': function (name, getter) { if (typeof getter !== 'function') throw new TypeError('invalid getter usage'); define(Object(this), name, { get: getter, enumerable: true, configurable: true }); },
    'Object.prototype.__defineSetter__': function (name, setter) { if (typeof setter !== 'function') throw new TypeError('invalid setter usage'); define(Object(this), name, { set: setter, enumerable: true, configurable: true }); },
    'Object.prototype.__lookupGetter__': function (name) { for (let object = Object(this); object; object = Object.getPrototypeOf(object)) { const descriptor = Object.getOwnPropertyDescriptor(object, name); if (descriptor) return descriptor.get; } return undefined; },
    'Object.prototype.__lookupSetter__': function (name) { for (let object = Object(this); object; object = Object.getPrototypeOf(object)) { const descriptor = Object.getOwnPropertyDescriptor(object, name); if (descriptor) return descriptor.set; } return undefined; },
    'Object.groupBy': (items, callback) => { const groups = Object.create(null); let index = 0; for (const item of items) { const key = callback(item, index++); const property = typeof key === 'symbol' ? key : String(key); (groups[property] || (groups[property] = [])).push(item); } return groups; },
    'Map.groupBy': (items, callback) => { const groups = new Map(); let index = 0; for (const item of items) { const key = callback(item, index++); if (!groups.has(key)) groups.set(key, []); groups.get(key).push(item); } return groups; },
    'Array.fromAsync': items => Promise.resolve(Array.from(items)),
    'Promise.withResolvers': function () { let resolve; let reject; const promise = new this((a, b) => { resolve = a; reject = b; }); return { promise, resolve, reject }; },
    'Promise.try': function (callback, ...args) { return new this(resolve => resolve(callback(...args))); },
    'Error.captureStackTrace': object => { if (object === null || typeof object !== 'object') throw new TypeError('Error.captureStackTrace: Argument 1 is not an object.'); define(object, 'stack', { value: new Error().stack.split('\n').slice(1).join('\n'), writable: true, configurable: true }); },
    'Math.f16round': float16Round,
    'Math.sumPrecise': items => { let total = -0; for (const item of items) { if (typeof item !== 'number') throw new TypeError('Math.sumPrecise: value is not a number'); total += item; } return total; },
    'Set.prototype.union': function (other) { const result = new Set(this); for (const value of setLike(other).keys()) result.add(value); return result; },
    'Set.prototype.intersection': function (other) { const like = setLike(other); const result = new Set(); for (const value of this) if (like.has(value)) result.add(value); return result; },
    'Set.prototype.difference': function (other) { const like = setLike(other); const result = new Set(); for (const value of this) if (!like.has(value)) result.add(value); return result; },
    'Set.prototype.symmetricDifference': function (other) { const result = new Set(this); for (const value of setLike(other).keys()) { if (this.has(value)) result.delete(value); else result.add(value); } return result; },
    'Set.prototype.isSubsetOf': function (other) { const like = setLike(other); for (const value of this) if (!like.has(value)) return false; return true; },
    'Set.prototype.isSupersetOf': function (other) { for (const value of setLike(other).keys()) if (!this.has(value)) return false; return true; },
    'Set.prototype.isDisjointFrom': function (other) { const like = setLike(other); for (const value of this) if (like.has(value)) return false; return true; },
    'Map.prototype.getOrInsert': function (key, value) { if (!this.has(key)) this.set(key, value); return this.get(key); },
    'Map.prototype.getOrInsertComputed': function (key, callback) { if (!this.has(key)) this.set(key, callback(key)); return this.get(key); },
    'WeakMap.prototype.getOrInsert': function (key, value) { if (!this.has(key)) this.set(key, value); return this.get(key); },
    'WeakMap.prototype.getOrInsertComputed': function (key, callback) { if (!this.has(key)) this.set(key, callback(key)); return this.get(key); },
    'RegExp.escape': value => { if (typeof value !== 'string') throw new TypeError('RegExp.escape: Argument 1 is not a string.'); return value.replace(/[\\^$.*+?()[\]{}|\/]/g, '\\$&'); },
    'Uint8Array.fromBase64': text => { const binary = g.atob(String(text).replace(/-/g, '+').replace(/_/g, '/')); const bytes = new Uint8Array(binary.length); for (let index = 0; index < binary.length; index++) bytes[index] = binary.charCodeAt(index); return bytes; },
    'Uint8Array.prototype.toBase64': function () { let binary = ''; for (let index = 0; index < this.length; index++) binary += String.fromCharCode(this[index]); return g.btoa(binary); },
    'Atomics.isLockFree': size => [1, 2, 4, 8].includes(Number(size)),
    'Atomics.load': (array, index) => array[index],
    'Atomics.store': (array, index, value) => (array[index] = value, array[index]),
    'Atomics.add': (array, index, value) => { const old = array[index]; array[index] = old + value; return old; },
    'Atomics.sub': (array, index, value) => { const old = array[index]; array[index] = old - value; return old; },
    'Atomics.and': (array, index, value) => { const old = array[index]; array[index] = old & value; return old; },
    'Atomics.or': (array, index, value) => { const old = array[index]; array[index] = old | value; return old; },
    'Atomics.xor': (array, index, value) => { const old = array[index]; array[index] = old ^ value; return old; },
    'Atomics.exchange': (array, index, value) => { const old = array[index]; array[index] = value; return old; },
    'Atomics.compareExchange': (array, index, expected, value) => { const old = array[index]; if (old === expected) array[index] = value; return old; },
    'Atomics.notify': () => 0,
    'Atomics.pause': () => undefined,
    '%IteratorPrototype%.map': function* (mapper) { let index = 0; for (const value of { [Symbol.iterator]: () => this }) yield mapper(value, index++); },
    '%IteratorPrototype%.filter': function* (predicate) { let index = 0; for (const value of { [Symbol.iterator]: () => this }) if (predicate(value, index++)) yield value; },
    '%IteratorPrototype%.take': function* (limit) { let remaining = Number(limit); if (remaining <= 0) return; for (const value of { [Symbol.iterator]: () => this }) { yield value; if (--remaining <= 0) return; } },
    '%IteratorPrototype%.drop': function* (limit) { let remaining = Number(limit); for (const value of { [Symbol.iterator]: () => this }) { if (remaining > 0) { remaining--; continue; } yield value; } },
    '%IteratorPrototype%.flatMap': function* (mapper) { let index = 0; for (const value of { [Symbol.iterator]: () => this }) yield* mapper(value, index++); },
    '%IteratorPrototype%.reduce': function (reducer, ...initial) { let index = 0; let accumulator = initial[0]; let first = initial.length === 0; for (const value of { [Symbol.iterator]: () => this }) { if (first) { accumulator = value; first = false; index++; continue; } accumulator = reducer(accumulator, value, index++); } if (first) throw new TypeError('reduce of empty iterator with no initial value'); return accumulator; },
    '%IteratorPrototype%.toArray': function () { return Array.from({ [Symbol.iterator]: () => this }); },
    '%IteratorPrototype%.forEach': function (callback) { let index = 0; for (const value of { [Symbol.iterator]: () => this }) callback(value, index++); },
    '%IteratorPrototype%.some': function (predicate) { let index = 0; for (const value of { [Symbol.iterator]: () => this }) if (predicate(value, index++)) return true; return false; },
    '%IteratorPrototype%.every': function (predicate) { let index = 0; for (const value of { [Symbol.iterator]: () => this }) if (!predicate(value, index++)) return false; return true; },
    '%IteratorPrototype%.find': function (predicate) { let index = 0; for (const value of { [Symbol.iterator]: () => this }) if (predicate(value, index++)) return value; return undefined; },
    '%IteratorPrototype%.@@dispose': function () { const close = this.return; if (close !== undefined) close.call(this); },
  };
  const builtinAccessors = {
    '%IteratorPrototype%.constructor': [function () { return g.Iterator; }, function (value) { define(this, 'constructor', { value, writable: true, enumerable: false, configurable: true }); }],
    '%IteratorPrototype%.@@toStringTag': [function () { return 'Iterator'; }, function (value) { define(this, Symbol.toStringTag, { value, writable: true, enumerable: false, configurable: true }); }],
    'RegExp.prototype.hasIndices': [function () { if (this === RegExp.prototype) return undefined; if (!(this instanceof RegExp)) throw new TypeError('RegExp.prototype.hasIndices getter called on non-RegExp object'); return false; }, null],
    'RegExp.prototype.unicodeSets': [function () { if (this === RegExp.prototype) return undefined; if (!(this instanceof RegExp)) throw new TypeError('RegExp.prototype.unicodeSets getter called on non-RegExp object'); return false; }, null],
    'ArrayBuffer.prototype.maxByteLength': [function () { return this.byteLength; }, null],
    'ArrayBuffer.prototype.resizable': [function () { return false; }, null],
    'ArrayBuffer.prototype.detached': [function () { return false; }, null],
  };
  const stubFunction = (entry, constructor) => {
    const implementation = constructor ? function () {} : { [entry.fn || 'value']() { return undefined; } }[entry.fn || 'value'];
    if (constructor) define(implementation, 'prototype', { value: Object.create(Object.prototype), writable: false, enumerable: false, configurable: false });
    return implementation;
  };
  const alignBuiltinObject = (path, own) => {
    const target = resolveBuiltinPath(path);
    if (target === undefined || target === null) return;
    const listed = new Set();
    for (const entry of own) {
      const key = entry.n.startsWith('@@') ? Symbol[entry.n.slice(2)] : entry.n;
      if (key === undefined) continue;
      listed.add(key);
      if (Object.prototype.hasOwnProperty.call(target, key)) continue;
      const fullName = path + '.' + entry.n;
      const flags = entry.f || '';
      if (entry.k === 'm') {
        let value = builtinImplementations[fullName];
        if (value === undefined) value = stubFunction(entry, entry.ctor);
        if (!builtinImplementations[fullName] || builtinImplementations[fullName] !== Date.prototype.toUTCString) {
          native(value, entry.fn, entry.fn);
          setLength(value, entry.l || 0);
        }
        define(target, key, { value, writable: has(flags, 'w'), enumerable: has(flags, 'e'), configurable: has(flags, 'c') });
      } else if (entry.k === 'a') {
        const pair = builtinAccessors[fullName] || [entry.g ? function () { return undefined; } : null, entry.s ? function () {} : null];
        const getter = entry.g ? native(pair[0] || function () { return undefined; }, entry.g, entry.g) : undefined;
        const setter = entry.s ? native(pair[1] || function () {}, entry.s, entry.s) : undefined;
        if (getter) setLength(getter, 0);
        if (setter) setLength(setter, 1);
        define(target, key, { get: getter, set: setter, enumerable: has(flags, 'e'), configurable: has(flags, 'c') });
      } else if (entry.k === 'o') {
        const value = {};
        const tag = /^\[object (.*)\]$/.exec(entry.tag || '');
        if (tag && tag[1] !== 'Object') define(value, Symbol.toStringTag, { value: tag[1], configurable: true });
        define(target, key, { value, writable: has(flags, 'w'), enumerable: has(flags, 'e'), configurable: has(flags, 'c') });
      } else if (entry.k === 'v') {
        define(target, key, { value: decode(entry.v), writable: has(flags, 'w'), enumerable: has(flags, 'e'), configurable: has(flags, 'c') });
      }
    }
    for (const key of Reflect.ownKeys(target)) {
      if (listed.has(key)) continue;
      const descriptor = Object.getOwnPropertyDescriptor(target, key);
      if (descriptor && descriptor.configurable) delete target[key];
    }
    if (host.orderKeys) host.orderKeys(target, own.map(entry => entry.n).filter(name => !name.startsWith('@@')));
  };
  if (typeof g.Iterator === 'function' && g.Iterator.prototype !== iteratorPrototype) {
    const Iterator = function Iterator() { if (new.target === undefined || new.target === Iterator) throw new TypeError('Iterator constructor can\'t be used directly'); };
    native(Iterator, 'Iterator', 'Iterator');
    define(Iterator, 'prototype', { value: iteratorPrototype, writable: false, enumerable: false, configurable: false });
    define(g, 'Iterator', { value: Iterator, writable: true, enumerable: false, configurable: true });
    ctors.Iterator = Iterator;
    protos.Iterator = iteratorPrototype;
  }
  if (host.intl) host.intl(g.Intl, host.intlHost, { native, setLength, define });
  for (const item of shape.builtins || []) alignBuiltinObject(item.path, item.own);
  host.onInstalled && host.onInstalled(api);
  return api;
})

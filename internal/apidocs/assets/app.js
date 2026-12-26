(function () {
  'use strict';

  var METHODS = ['get', 'put', 'post', 'delete', 'options', 'head', 'patch', 'trace'];

  var state = {
    spec: null,
    operations: [],
    tagGroups: [],
    activeKey: null,
    filter: '',
    hasYaml: false,
    specLoaded: false
  };

  function $(sel, root) {
    return (root || document).querySelector(sel);
  }

  function h(tag, attrs) {
    var node = document.createElement(tag);
    if (attrs) {
      Object.keys(attrs).forEach(function (key) {
        var val = attrs[key];
        if (val === undefined || val === null || val === false) return;
        if (key === 'class') {
          node.className = val;
        } else if (key === 'html') {
          node.innerHTML = val;
        } else if (key === 'dataset') {
          Object.keys(val).forEach(function (d) { node.dataset[d] = val[d]; });
        } else if (key === 'onclick' && typeof val === 'function') {
          node.addEventListener('click', val);
        } else if (val === true) {
          node.setAttribute(key, '');
        } else {
          node.setAttribute(key, String(val));
        }
      });
    }
    for (var i = 2; i < arguments.length; i++) {
      appendChild(node, arguments[i]);
    }
    return node;
  }

  function appendChild(parent, child) {
    if (child === null || child === undefined || child === false) return;
    if (Array.isArray(child)) {
      child.forEach(function (c) { appendChild(parent, c); });
      return;
    }
    if (child instanceof Node) {
      parent.appendChild(child);
    } else {
      parent.appendChild(document.createTextNode(String(child)));
    }
  }

  document.addEventListener('DOMContentLoaded', function () {
    setupTheme();
    setupNav();
    setupSearch();
    window.addEventListener('hashchange', render);
    loadSpec();
  });

  function setupTheme() {
    var root = document.documentElement;
    var btn = $('#theme-toggle');
    var icon = $('#theme-icon');
    var media = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;

    function currentTheme() {
      if (root.dataset.theme === 'light' || root.dataset.theme === 'dark') return root.dataset.theme;
      return media && media.matches ? 'dark' : 'light';
    }

    function update() {
      var dark = currentTheme() === 'dark';
      if (icon) icon.textContent = dark ? '☀' : '☾';
      if (btn) {
        btn.setAttribute('aria-label', dark ? 'Switch to light theme' : 'Switch to dark theme');
        btn.title = dark ? 'Switch to light theme' : 'Switch to dark theme';
      }
    }

    if (btn) {
      btn.addEventListener('click', function () {
        var next = currentTheme() === 'dark' ? 'light' : 'dark';
        root.dataset.theme = next;
        try { localStorage.setItem('apidocs-theme', next); } catch (e) {}
        update();
      });
    }
    if (media && media.addEventListener) media.addEventListener('change', update);
    update();
  }

  function setupNav() {
    var body = document.body;
    var toggle = $('#nav-toggle');
    var backdrop = $('#nav-backdrop');

    function setOpen(open) {
      body.classList.toggle('nav-open', open);
      if (toggle) toggle.setAttribute('aria-expanded', String(open));
      if (backdrop) backdrop.hidden = !open;
    }

    if (toggle) {
      toggle.addEventListener('click', function () {
        setOpen(!body.classList.contains('nav-open'));
      });
    }
    if (backdrop) backdrop.addEventListener('click', function () { setOpen(false); });
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape') setOpen(false);
    });
    var groups = $('#nav-groups');
    if (groups) {
      groups.addEventListener('click', function (e) {
        if (e.target.closest && e.target.closest('a')) setOpen(false);
      });
    }
  }

  function setupSearch() {
    var input = $('#search');
    if (!input) return;
    input.addEventListener('input', function () {
      state.filter = input.value.trim().toLowerCase();
      renderSidebar();
    });
    document.addEventListener('keydown', function (e) {
      var tag = (e.target && e.target.tagName) || '';
      var typing = tag === 'INPUT' || tag === 'TEXTAREA' || (e.target && e.target.isContentEditable);
      if (e.key === '/' && !typing) {
        e.preventDefault();
        input.focus();
        input.select();
      } else if (e.key === 'Escape' && document.activeElement === input) {
        input.value = '';
        state.filter = '';
        renderSidebar();
        input.blur();
      }
    });
  }

  async function loadSpec() {
    renderLoading();
    try {
      var res = await fetch('./openapi.json', { cache: 'no-cache', headers: { Accept: 'application/json' } });
      if (!res.ok) throw new Error('HTTP ' + res.status + ' ' + res.statusText);
      var spec;
      try {
        spec = await res.json();
      } catch (parseErr) {
        throw new Error('openapi.json is not valid JSON: ' + parseErr.message);
      }
      validateSpec(spec);
      state.spec = spec;
      state.operations = [];
      state.activeKey = null;
      state.filter = '';
      state.hasYaml = await probeYaml();
      indexOperations();
      applySpecChrome();
      renderSidebar();
      render();
    } catch (err) {
      state.spec = null;
      showLoadError(err);
    }
  }

  function validateSpec(spec) {
    if (!spec || typeof spec !== 'object' || Array.isArray(spec)) {
      throw new Error('openapi.json must contain a JSON object');
    }
    if (typeof spec.openapi !== 'string' || !spec.openapi.startsWith('3.')) {
      throw new Error('openapi.json is missing a valid "openapi" version (expected 3.1.x)');
    }
    if (!spec.paths || typeof spec.paths !== 'object' || Array.isArray(spec.paths)) {
      throw new Error('openapi.json is missing a "paths" object');
    }
  }

  async function probeYaml() {
    try {
      var res = await fetch('./openapi.yaml', { method: 'HEAD', cache: 'no-cache' });
      return res.ok;
    } catch (e) {
      return false;
    }
  }

  function applySpecChrome() {
    var info = (state.spec && state.spec.info) || {};
    var title = info.title || 'API Documentation';
    var titleEl = $('#spec-title');
    var versionEl = $('#spec-version');
    var yamlLink = $('#link-yaml');
    if (titleEl) titleEl.textContent = title;
    if (versionEl) {
      if (info.version) {
        versionEl.textContent = 'v' + info.version;
        versionEl.hidden = false;
      } else {
        versionEl.hidden = true;
      }
    }
    if (yamlLink) yamlLink.hidden = !state.hasYaml;
    document.title = title + ' · API Documentation';
  }

  function indexOperations() {
    var spec = state.spec;
    var tagMeta = new Map();
    var tagOrder = [];
    (Array.isArray(spec.tags) ? spec.tags : []).forEach(function (t) {
      if (t && typeof t.name === 'string' && !tagMeta.has(t.name)) {
        tagMeta.set(t.name, t);
        tagOrder.push(t.name);
      }
    });
    var groups = new Map();
    var paths = spec.paths || {};
    Object.keys(paths).forEach(function (p) {
      var item = paths[p];
      if (!item || typeof item !== 'object') return;
      METHODS.forEach(function (m) {
        var op = item[m];
        if (!op || typeof op !== 'object') return;
        var method = m.toUpperCase();
        var tags = Array.isArray(op.tags) && op.tags.length ? op.tags.map(String) : ['Other'];
        var tag = tags[0];
        var rec = {
          method: method,
          methodLower: m,
          path: p,
          key: method + ' ' + p,
          op: op,
          pathItem: item,
          tag: tag,
          tags: tags,
          summary: op.summary || '',
          operationId: op.operationId || ''
        };
        state.operations.push(rec);
        if (!groups.has(tag)) groups.set(tag, []);
        groups.get(tag).push(rec);
        if (!tagMeta.has(tag)) {
          tagMeta.set(tag, { name: tag, description: '' });
          tagOrder.push(tag);
        }
      });
    });
    state.tagGroups = tagOrder.map(function (name) {
      return {
        name: name,
        description: (tagMeta.get(name) || {}).description || '',
        items: groups.get(name) || []
      };
    }).filter(function (g) { return g.items.length > 0; });
  }

  function opHref(rec) {
    return '#/op/' + encodeURIComponent(rec.key);
  }

  function matchesFilter(rec, filter) {
    if (!filter) return true;
    var hay = [rec.method, rec.methodLower, rec.path, rec.summary, rec.operationId, rec.tag, rec.tags.join(' ')]
      .join(' ').toLowerCase();
    return filter.split(/\s+/).every(function (term) { return hay.indexOf(term) !== -1; });
  }

  function renderSidebar() {
    var container = $('#nav-groups');
    if (!container) return;
    var filter = state.filter;
    var frag = document.createDocumentFragment();
    var shown = 0;

    state.tagGroups.forEach(function (group) {
      var items = group.items.filter(function (rec) { return matchesFilter(rec, filter); });
      if (!items.length) return;
      var count = 0;
      items.forEach(function (rec) {
        if (rec.key === state.activeKey) shown++;
        count++;
      });
      frag.appendChild(h('div', { class: 'nav-tag' },
        h('span', null, group.name),
        h('span', { class: 'nav-tag-count' }, String(count))
      ));
      items.forEach(function (rec) {
        frag.appendChild(h('a', {
          class: 'nav-item' + (state.activeKey === rec.key ? ' active' : ''),
          href: opHref(rec),
          title: rec.summary || rec.key,
          dataset: { key: rec.key }
        },
          h('span', { class: 'method-badge method-' + rec.methodLower }, rec.method),
          h('span', { class: 'nav-path' }, rec.path)
        ));
      });
    });

    var total = 0;
    state.tagGroups.forEach(function (g) {
      total += g.items.filter(function (rec) { return matchesFilter(rec, filter); }).length;
    });
    if (!total) {
      frag.appendChild(h('div', { class: 'nav-empty' },
        filter ? 'No endpoints match your filter.' : 'No endpoints in this specification yet.'
      ));
    }
    container.replaceChildren(frag);
  }

  function renderLoading() {
    var main = $('#main');
    if (!main) return;
    main.replaceChildren(h('div', { class: 'loading-card' },
      h('div', { class: 'spinner', 'aria-hidden': 'true' }),
      h('p', null, 'Loading API specification…')
    ));
  }

  function showLoadError(err) {
    var main = $('#main');
    var nav = $('#nav-groups');
    if (nav) nav.replaceChildren(h('div', { class: 'nav-empty' }, 'Specification unavailable.'));
    if (!main) return;
    main.replaceChildren(h('div', { class: 'card error-card' },
      h('h2', null, 'Unable to load API specification'),
      h('p', null, 'The documentation viewer could not fetch ./openapi.json: ' +
        (err && err.message ? err.message : String(err))),
      h('p', null, 'Make sure the server is running and the documentation handler is mounted at this URL.'),
      h('div', null,
        h('button', { class: 'meta-btn meta-btn-primary', type: 'button', onclick: loadSpec }, 'Retry'),
        ' ',
        h('a', { class: 'meta-btn', href: './openapi.json', target: '_blank', rel: 'noopener' }, 'Open openapi.json'),
        ' ',
        h('a', { class: 'meta-btn', href: './openapi.yaml', target: '_blank', rel: 'noopener' }, 'Open openapi.yaml')
      )
    ));
  }

  function render() {
    if (!state.spec) return;
    var route = parseHash();
    var main = $('#main');
    if (!main) return;
    var rec = null;
    if (route.view === 'op') {
      rec = state.operations.find(function (r) { return r.key === route.key; }) || null;
    }
    state.activeKey = rec ? rec.key : null;
    renderSidebar();
    if (route.view === 'op' && rec) {
      renderOperation(main, rec);
      var info = state.spec.info || {};
      document.title = rec.method + ' ' + rec.path + ' · ' + (info.title || 'API Documentation');
    } else if (route.view === 'op') {
      renderNotFound(main, route.key);
    } else {
      renderOverview(main);
      var info2 = state.spec.info || {};
      document.title = (info2.title || 'API Documentation') + ' · API Documentation';
    }
    main.scrollTop = 0;
    if (window.scrollY > 0) window.scrollTo(0, 0);
  }

  function renderNotFound(main, key) {
    main.replaceChildren(h('div', { class: 'card empty-state' },
      h('div', { class: 'empty-icon', 'aria-hidden': 'true' }, '?'),
      h('h2', null, 'Endpoint not found'),
      h('p', null, 'No operation in the loaded specification matches ' + key + '.'),
      h('a', { class: 'meta-btn meta-btn-primary', href: '#/overview' }, 'Back to overview')
    ));
  }

  function parseHash() {
    var raw = location.hash || '';
    if (raw.indexOf('#/op/') === 0) {
      try {
        return { view: 'op', key: decodeURIComponent(raw.slice(5)) };
      } catch (e) {
        return { view: 'overview' };
      }
    }
    return { view: 'overview' };
  }

  /* ---------- helpers ---------- */

  function resolveRef(ref, root) {
    if (typeof ref !== 'string' || ref.indexOf('#/') !== 0) return undefined;
    var parts = ref.slice(2).split('/').map(function (p) {
      return decodeURIComponent(p.replace(/~1/g, '/').replace(/~0/g, '~'));
    });
    var cur = root === undefined ? state.spec : root;
    for (var i = 0; i < parts.length; i++) {
      if (cur === null || cur === undefined || typeof cur !== 'object') return undefined;
      cur = cur[parts[i]];
    }
    return cur;
  }

  function refName(ref) {
    if (typeof ref !== 'string') return null;
    var idx = ref.lastIndexOf('/');
    var name = idx >= 0 ? ref.slice(idx + 1) : ref;
    return decodeURIComponent(name.replace(/~1/g, '/').replace(/~0/g, '~'));
  }

  function deref(obj) {
    var cur = obj;
    var guard = 0;
    while (cur && typeof cur === 'object' && typeof cur.$ref === 'string' && guard++ < 25) {
      var next = resolveRef(cur.$ref);
      if (!next) break;
      cur = next;
    }
    return cur;
  }

  function escHtml(s) {
    return String(s)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function inlineMd(text) {
    var codes = [];
    var s = text.replace(/`([^`]+)`/g, function (m, c) {
      codes.push(c);
      return '\u0000' + (codes.length - 1) + '\u0000';
    });
    s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    s = s.replace(/(^|[^*])\*([^*\n]+)\*/g, '$1<em>$2</em>');
    s = s.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, function (m, label, url) {
      var safe = /^(https?:\/\/|\/|#|\.\/)/i.test(url) ? url : '#';
      var ext = safe.indexOf('http') === 0 ? ' target="_blank" rel="noopener"' : '';
      return '<a href="' + safe + '"' + ext + '>' + label + '</a>';
    });
    s = s.replace(/\u0000(\d+)\u0000/g, function (m, i) {
      return '<code>' + codes[Number(i)] + '</code>';
    });
    return s;
  }

  function mdToHtml(src) {
    if (src === null || src === undefined) return '';
    var lines = String(src).replace(/\r\n?/g, '\n').split('\n');
    var html = '';
    var para = [];
    var i = 0;

    function flushPara() {
      if (para.length) {
        html += '<p>' + inlineMd(para.join(' ')) + '</p>';
        para = [];
      }
    }

    while (i < lines.length) {
      var line = lines[i];

      if (/^```/.test(line)) {
        flushPara();
        var buf = [];
        i++;
        while (i < lines.length && !/^```/.test(lines[i])) {
          buf.push(lines[i]);
          i++;
        }
        if (i < lines.length) i++;
        html += '<pre><code>' + escHtml(buf.join('\n')) + '</code></pre>';
        continue;
      }

      if (/^\s*$/.test(line)) {
        flushPara();
        i++;
        continue;
      }

      var heading = line.match(/^(#{1,6})\s+(.*)$/);
      if (heading) {
        flushPara();
        var level = Math.min(heading[1].length + 1, 4);
        html += '<h' + level + '>' + inlineMd(escHtml(heading[2])) + '</h' + level + '>';
        i++;
        continue;
      }

      if (/^\s*(?:---+|\*\*\*+)\s*$/.test(line)) {
        flushPara();
        html += '<hr>';
        i++;
        continue;
      }

      if (line.indexOf('|') !== -1 && i + 1 < lines.length &&
          /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(lines[i + 1])) {
        flushPara();
        var splitRow = function (row) {
          return row.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map(function (cell) {
            return inlineMd(escHtml(cell.trim()));
          });
        };
        var head = splitRow(line);
        i += 2;
        var body = '';
        while (i < lines.length && lines[i].indexOf('|') !== -1 && !/^\s*$/.test(lines[i])) {
          body += '<tr>' + splitRow(lines[i]).map(function (cell) { return '<td>' + cell + '</td>'; }).join('') + '</tr>';
          i++;
        }
        html += '<table><thead><tr>' + head.map(function (cell) { return '<th>' + cell + '</th>'; }).join('') +
          '</tr></thead><tbody>' + body + '</tbody></table>';
        continue;
      }

      if (/^>\s?/.test(line)) {
        flushPara();
        var quote = [];
        while (i < lines.length && /^>\s?/.test(lines[i])) {
          quote.push(lines[i].replace(/^>\s?/, ''));
          i++;
        }
        html += '<blockquote>' + mdToHtml(quote.join('\n')) + '</blockquote>';
        continue;
      }

      if (/^\s*([-*+]|\d+\.)\s+/.test(line)) {
        flushPara();
        var ordered = /^\s*\d+\./.test(line);
        var listHtml = '';
        while (i < lines.length && /^\s*([-*+]|\d+\.)\s+/.test(lines[i]) &&
               /^\s*\d+\./.test(lines[i]) === ordered) {
          var content = lines[i].replace(/^\s*([-*+]|\d+\.)\s+/, '');
          listHtml += '<li>' + inlineMd(escHtml(content)) + '</li>';
          i++;
        }
        html += (ordered ? '<ol>' : '<ul>') + listHtml + (ordered ? '</ol>' : '</ul>');
        continue;
      }

      para.push(escHtml(line.trim()));
      i++;
    }
    flushPara();
    return html;
  }

  function mdNode(src, className) {
    var div = document.createElement('div');
    div.className = className || 'desc';
    div.innerHTML = mdToHtml(src);
    return div;
  }

  function fmtJson(value) {
    try {
      return JSON.stringify(value, null, 2);
    } catch (e) {
      return String(value);
    }
  }

  function serverUrl(server) {
    var url = (server && server.url) || '/';
    if (url === '/') return location.origin;
    if (url.charAt(0) === '/') return location.origin + url.replace(/\/$/, '');
    return url.replace(/\/$/, '');
  }

  function renderMarkdownCard(title, text) {
    if (!text) return null;
    return h('section', { class: 'card' },
      h('h2', { class: 'section-heading' }, title),
      mdNode(text)
    );
  }

  /* ---------- overview ---------- */

  function renderOverview(main) {
    var spec = state.spec;
    var info = spec.info || {};
    var nodes = [];

    var metaButtons = [];
    metaButtons.push(h('a', { class: 'meta-btn meta-btn-primary', href: './openapi.json', target: '_blank', rel: 'noopener' }, 'OpenAPI JSON'));
    if (state.hasYaml) {
      metaButtons.push(h('a', { class: 'meta-btn', href: './openapi.yaml', target: '_blank', rel: 'noopener' }, 'OpenAPI YAML'));
    }

    var hero = h('section', { class: 'card hero' },
      h('div', { class: 'hero-top' },
        h('h1', null, info.title || 'API Documentation'),
        info.version ? h('span', { class: 'hero-version' }, 'v' + info.version) : null,
        spec.openapi ? h('span', { class: 'oa-chip' }, 'OpenAPI ' + spec.openapi) : null
      ),
      info.summary ? h('p', { class: 'hero-summary' }, info.summary) : null,
      info.description ? mdNode(info.description) : null,
      h('div', { class: 'hero-meta' }, metaButtons),
      typeof spec['x-generated'] === 'string'
        ? h('div', { class: 'generated-note' }, spec['x-generated'])
        : null
    );
    nodes.push(hero);

    var servers = Array.isArray(spec.servers) ? spec.servers : [];
    if (servers.length) {
      nodes.push(h('section', { class: 'card' },
        h('h2', { class: 'section-heading' }, 'Base URL'),
        h('div', { class: 'server-list' }, servers.map(function (server) {
          var resolved = serverUrl(server);
          return h('div', { class: 'server-item' },
            h('span', { class: 'server-url' }, resolved),
            server.url && server.url.indexOf('http') !== 0 ? h('span', { class: 'pill' }, server.url) : null,
            server.description ? h('span', { class: 'muted small' }, server.description) : null
          );
        }))
      ));
    }

    var schemes = (spec.components && spec.components.securitySchemes) || {};
    var schemeNames = Object.keys(schemes);
    var globalSecurity = Array.isArray(spec.security) ? spec.security : [];
    if (schemeNames.length || globalSecurity.length) {
      var authChildren = [];
      if (globalSecurity.length) {
        authChildren.push(h('div', { class: 'auth-requirements' }, renderSecurityRequirements(globalSecurity, schemes)));
      }
      if (schemeNames.length) {
        authChildren.push(h('div', { class: 'subsection-title' }, 'Security schemes'));
        authChildren.push(h('div', { class: 'auth-grid' }, schemeNames.map(function (name) {
          var scheme = schemes[name] || {};
          var meta = [];
          if (scheme.type) meta.push(scheme.type);
          if (scheme.scheme) meta.push(scheme.scheme);
          if (scheme.bearerFormat) meta.push('format: ' + scheme.bearerFormat);
          if (scheme.in) meta.push('in: ' + scheme.in);
          if (scheme.name) meta.push('name: ' + scheme.name);
          if (scheme.openIdConnectUrl) meta.push('openIdConnectUrl: ' + scheme.openIdConnectUrl);
          return h('div', { class: 'auth-card' },
            h('div', { class: 'auth-card-head' },
              h('span', { class: 'auth-name' }, name),
              scheme.type ? h('span', { class: 'pill' }, scheme.type) : null
            ),
            meta.length ? h('div', { class: 'auth-meta' }, meta.join(' · ')) : null,
            scheme.description ? h('div', { style: 'margin-top:8px' }, mdNode(scheme.description, 'desc')) : null
          );
        })));
      }
      nodes.push(h('section', { class: 'card' },
        h('h2', { class: 'section-heading' }, 'Authentication'),
        authChildren
      ));
    }

    var operations = state.operations;
    if (!operations.length) {
      nodes.push(h('section', { class: 'card empty-state' },
        h('div', { class: 'empty-icon', 'aria-hidden': 'true' }, '{}'),
        h('h2', null, 'No endpoints in this specification yet'),
        h('p', null, 'The embedded openapi.json currently defines an empty paths object. ' +
          'Once the generator populates it from the Go route metadata and types, every endpoint will appear here automatically.'),
        h('p', { class: 'small' }, 'Nothing in this viewer is hard-coded: it renders the embedded specification as-is.')
      ));
    } else {
      var groups = state.tagGroups.map(function (group) {
        return h('div', { class: 'overview-group' },
          h('h3', { class: 'overview-group-title' },
            group.name,
            h('span', { class: 'pill' }, String(group.items.length))
          ),
          group.description ? h('div', { class: 'muted small', style: 'margin-bottom:8px' }, group.description) : null,
          h('div', { class: 'overview-endpoints' }, group.items.map(function (rec) {
            return h('a', { class: 'overview-endpoint', href: opHref(rec) },
              h('span', { class: 'method-badge method-' + rec.methodLower }, rec.method),
              h('span', { class: 'ep-path' }, rec.path),
              rec.summary ? h('span', { class: 'ep-summary' }, rec.summary) : null
            );
          }))
        );
      });
      nodes.push(h('section', { class: 'card' },
        h('h2', { class: 'section-heading' },
          h('span', null, 'Endpoints'),
          h('span', { class: 'muted' }, operations.length + ' operation' + (operations.length === 1 ? '' : 's'))
        ),
        groups
      ));
    }

    var tagDescriptions = (Array.isArray(spec.tags) ? spec.tags : []).filter(function (t) {
      return t && t.name && t.description && !state.tagGroups.some(function (g) { return g.name === t.name; });
    });
    if (tagDescriptions.length) {
      nodes.push(h('section', { class: 'card' },
        h('h2', { class: 'section-heading' }, 'Tags'),
        h('div', { class: 'auth-grid' }, tagDescriptions.map(function (t) {
          return h('div', { class: 'auth-card' },
            h('div', { class: 'auth-card-head' }, h('span', { class: 'auth-name' }, t.name)),
            t.description ? mdNode(t.description) : null
          );
        }))
      ));
    }

    if (info.contact || info.license) {
      var extras = [];
      if (info.contact) {
        var c = info.contact;
        var contactBits = [c.name, c.email, c.url].filter(Boolean).join(' · ');
        if (contactBits) extras.push(h('div', { class: 'small' }, 'Contact: ' + contactBits));
      }
      if (info.license) {
        var l = info.license;
        extras.push(h('div', { class: 'small' }, 'License: ' + [l.name, l.identifier || l.url].filter(Boolean).join(' · ')));
      }
      if (extras.length) nodes.push(h('section', { class: 'card' }, extras));
    }

    main.replaceChildren.apply(main, nodes);
  }

  /* ---------- operation detail ---------- */

  function renderSecurityRequirements(security, schemes) {
    var nodes = [];
    if (!Array.isArray(security) || !security.length) {
      return [h('div', { class: 'auth-line' }, h('span', { class: 'badge badge-public' }, 'Public'))];
    }
    security.forEach(function (req, idx) {
      if (idx > 0) nodes.push(h('span', { class: 'auth-or' }, 'or'));
      var keys = req && typeof req === 'object' ? Object.keys(req) : [];
      if (!keys.length) {
        nodes.push(h('div', { class: 'auth-line' },
          h('span', { class: 'badge badge-public' }, 'Anonymous / signed URL'),
          h('span', { class: 'muted small' }, 'No header token required for this alternative')
        ));
        return;
      }
      var line = h('div', { class: 'auth-line' });
      keys.forEach(function (name, i) {
        if (i > 0) line.appendChild(h('span', { class: 'muted small' }, '+'));
        var scheme = schemes && schemes[name];
        var meta = '';
        if (scheme) {
          if (scheme.type === 'apiKey') meta = (scheme.in || 'apiKey') + ' ' + (scheme.name || '');
          else if (scheme.type === 'http') meta = scheme.scheme || 'http';
          else meta = scheme.type || '';
        }
        var details = [];
        if (meta) details.push(meta);
        if (req[name] && Array.isArray(req[name]) && req[name].length) details.push('scopes: ' + req[name].join(', '));
        line.appendChild(h('span', { class: 'badge badge-auth' }, name));
        if (details.length) line.appendChild(h('span', { class: 'muted small mono' }, details.join(' · ')));
      });
      nodes.push(line);
    });
    return nodes;
  }

  function effectiveSecurity(rec) {
    if (rec.op && Object.prototype.hasOwnProperty.call(rec.op, 'security')) {
      return Array.isArray(rec.op.security) ? rec.op.security : [];
    }
    if (state.spec && Object.prototype.hasOwnProperty.call(state.spec, 'security')) {
      return Array.isArray(state.spec.security) ? state.spec.security : [];
    }
    return null;
  }

  function collectParameters(rec) {
    var list = [];
    var seen = new Set();
    function add(arr) {
      (Array.isArray(arr) ? arr : []).forEach(function (raw) {
        var p = deref(raw);
        if (!p || !p.name) return;
        var k = (p.in || 'query') + ':' + p.name;
        if (seen.has(k)) return;
        seen.add(k);
        list.push(p);
      });
    }
    add(rec.op.parameters);
    add(rec.pathItem && rec.pathItem.parameters);
    var order = { path: 0, query: 1, header: 2, cookie: 3 };
    list.sort(function (a, b) {
      var oa = Object.prototype.hasOwnProperty.call(order, a.in) ? order[a.in] : 9;
      var ob = Object.prototype.hasOwnProperty.call(order, b.in) ? order[b.in] : 9;
      return oa - ob;
    });
    return list;
  }

  function firstContentSchema(content) {
    var types = Object.keys(content || {});
    if (!types.length) return null;
    var media = content[types[0]];
    return media && media.schema ? deref(media.schema) : null;
  }

  function sampleValue(param) {
    var schema = param.schema ? deref(param.schema) || {} : {};
    if (param.content) schema = firstContentSchema(param.content) || {};
    var val;
    if (Object.prototype.hasOwnProperty.call(param, 'example')) val = param.example;
    else if (param.examples && typeof param.examples === 'object' && !Array.isArray(param.examples)) {
      var names = Object.keys(param.examples);
      if (names.length) {
        var exObj = param.examples[names[0]];
        if (exObj && exObj.$ref) exObj = deref(exObj) || exObj;
        if (exObj && typeof exObj === 'object' && 'value' in exObj) val = exObj.value;
      }
    }
    if (val === undefined) {
      if (Object.prototype.hasOwnProperty.call(schema, 'example')) val = schema.example;
      else if (Object.prototype.hasOwnProperty.call(schema, 'default')) val = schema.default;
      else if (Array.isArray(schema.enum) && schema.enum.length) val = schema.enum[0];
    }
    if (val === undefined) {
      if (param.in === 'path') return '{' + param.name + '}';
      if (schema.type === 'integer' || schema.type === 'number') return 1;
      if (schema.type === 'boolean') return true;
      if (schema.type === 'array') return (schema.items && Array.isArray(deref(schema.items).enum) ? deref(schema.items).enum[0] : '');
      return '{' + param.name + '}';
    }
    if (Array.isArray(val)) return val.join(',');
    if (typeof val === 'object' && val !== null) return JSON.stringify(val);
    return val;
  }

  function buildCurl(rec) {
    var method = rec.method;
    var params = collectParameters(rec);
    var urlPath = rec.path.replace(/\{([^}]+)\}/g, function (m, name) {
      var p = params.find(function (x) { return x.in === 'path' && x.name === name; });
      return p ? String(sampleValue(p)) : name;
    });
    var queryParts = [];
    params.filter(function (p) { return p.in === 'query' && p.required; }).forEach(function (p) {
      var v = sampleValue(p);
      if (v !== undefined && v !== null && v !== '') {
        queryParts.push(encodeURIComponent(p.name) + '=' + encodeURIComponent(String(v)));
      }
    });
    var server = (Array.isArray(state.spec.servers) && state.spec.servers.length) ? state.spec.servers[0] : { url: '/' };
    var url = serverUrl(server) + urlPath;
    if (queryParts.length) url += '?' + queryParts.join('&');

    var lines = ["curl -i -X " + method + " '" + url + "'"];
    var security = effectiveSecurity(rec);
    var needsAuth = !!security && security.some(function (req) {
      return req && typeof req === 'object' && Object.keys(req).length > 0;
    });
    if (needsAuth) lines.push("  -H 'Authorization: Bearer $MINGYU_TOKEN'");

    var rb = rec.op.requestBody ? deref(rec.op.requestBody) : null;
    if (rb && rb.content && typeof rb.content === 'object') {
      var contentTypes = Object.keys(rb.content);
      var type = contentTypes.find(function (t) { return t.indexOf('json') !== -1; }) || contentTypes[0];
      if (type) {
        var media = rb.content[type] || {};
        var ex = getMediaExample(media);
        lines.push("  -H 'Content-Type: " + type + "'");
        if (ex && ex.value !== undefined) {
          var payload = JSON.stringify(ex.value, null, 2).replace(/'/g, "'\\''");
          lines.push("  -d '" + payload + "'");
        }
      }
    }
    return lines.join(' \\\n');
  }

  function renderOperation(main, rec) {
    var op = rec.op;
    var nodes = [];

    nodes.push(h('nav', { class: 'crumbs', 'aria-label': 'Breadcrumb' },
      h('a', { href: '#/overview' }, 'Overview'),
      h('span', null, '/'),
      h('span', null, rec.tag),
      h('span', null, '/'),
      h('span', { class: 'mono' }, rec.operationId || rec.key)
    ));

    nodes.push(h('section', { class: 'card op-header-card' },
      h('div', { class: 'op-title-row' },
        h('span', { class: 'method-badge method-' + rec.methodLower }, rec.method),
        h('span', { class: 'op-path' }, rec.path),
        op.deprecated ? h('span', { class: 'badge badge-deprecated' }, 'deprecated') : null
      ),
      rec.summary ? h('p', { class: 'op-summary' }, rec.summary) : null,
      op.description ? h('div', { style: 'margin-top:12px' }, mdNode(op.description)) : null,
      op.operationId ? h('div', { class: 'op-id' }, h('span', null, 'operationId:'), h('code', null, op.operationId)) : null,
      op.externalDocs && op.externalDocs.url
        ? h('div', { class: 'op-id' }, h('span', null, 'Docs:'),
            h('a', { href: op.externalDocs.url, target: '_blank', rel: 'noopener' },
              op.externalDocs.description || op.externalDocs.url))
        : null
    ));

    var security = effectiveSecurity(rec);
    var schemes = (state.spec.components && state.spec.components.securitySchemes) || {};
    var authBody;
    if (!security || !security.length) {
      authBody = h('div', { class: 'auth-line' },
        h('span', { class: 'badge badge-public' }, 'Public'),
        h('span', { class: 'muted small' }, 'No authentication required by this operation.')
      );
    } else {
      authBody = h('div', { class: 'auth-requirements' }, renderSecurityRequirements(security, schemes));
    }
    nodes.push(h('section', { class: 'card' },
      h('h2', { class: 'section-heading' }, 'Authentication'),
      authBody
    ));

    nodes.push(h('section', { class: 'card' },
      h('h2', { class: 'section-heading' }, 'Request sample'),
      codeBlock(buildCurl(rec), true)
    ));

    var params = collectParameters(rec);
    if (params.length) nodes.push(renderParametersCard(params));

    var rb = op.requestBody ? deref(op.requestBody) : null;
    if (rb) nodes.push(renderRequestBodyCard(rb));

    nodes.push(renderResponsesCard(op.responses || {}));

    main.replaceChildren.apply(main, nodes);
  }

  function renderParametersCard(params) {
    var rows = params.map(function (p) {
      var schema = p.content ? firstContentSchema(p.content) : (p.schema ? deref(p.schema) : {});
      schema = schema || {};
      var nameCell = h('td', null,
        h('span', { class: 'param-name' }, p.name)
      );
      if (p.required) {
        nameCell.appendChild(h('span', { class: 'badge badge-required', style: 'margin-left:6px' }, 'required'));
      }
      nameCell.appendChild(h('div', null, h('span', { class: 'param-in' }, p.in || 'query')));
      var typeCell = h('td', { class: 'param-type-cell' },
        h('span', { class: 'type-chip' }, schemaTypeLabel(schema) || 'any')
      );
      var bits = [];
      if (schema.format) bits.push(h('span', { class: 'pill' }, schema.format));
      if ('default' in schema) bits.push(h('span', { class: 'pill' }, 'default: ' + fmtCompact(schema.default)));
      if (Object.prototype.hasOwnProperty.call(p, 'example')) {
        bits.push(h('span', { class: 'pill' }, 'example: ' + fmtCompact(p.example)));
      } else if (Object.prototype.hasOwnProperty.call(schema, 'example')) {
        bits.push(h('span', { class: 'pill' }, 'example: ' + fmtCompact(schema.example)));
      }
      if (Array.isArray(schema.enum)) {
        bits.push(h('span', { class: 'enum-list' }, schema.enum.map(function (v) {
          return h('span', { class: 'pill' }, fmtCompact(v));
        })));
      }
      if (bits.length) typeCell.appendChild(h('div', { class: 'meta-line' }, bits));

      var descCell = h('td', { class: 'param-desc' });
      if (p.description) descCell.appendChild(mdNode(p.description));
      else if (schema.description) descCell.appendChild(mdNode(schema.description));
      if (p.deprecated) descCell.appendChild(h('div', { class: 'small muted' }, 'Deprecated'));
      if (p.content) {
        var ct = Object.keys(p.content)[0];
        if (ct) descCell.appendChild(h('div', { class: 'meta-line' }, h('span', { class: 'pill' }, 'content: ' + ct)));
      }
      return h('tr', null, nameCell, typeCell, descCell);
    });

    return h('section', { class: 'card' },
      h('h2', { class: 'section-heading' },
        h('span', null, 'Parameters'),
        h('span', { class: 'muted' }, String(params.length))
      ),
      h('div', { class: 'table-wrap' },
        h('table', { class: 'params-table' },
          h('thead', null, h('tr', null,
            h('th', null, 'Name'),
            h('th', null, 'Type'),
            h('th', null, 'Description')
          )),
          h('tbody', null, rows)
        )
      )
    );
  }

  function renderRequestBodyCard(rb) {
    var children = [
      h('h2', { class: 'section-heading' },
        h('span', null, 'Request body'),
        rb.required ? h('span', { class: 'badge badge-required' }, 'required') : h('span', { class: 'badge badge-optional' }, 'optional')
      )
    ];
    if (rb.description) children.push(mdNode(rb.description));
    var content = rb.content && typeof rb.content === 'object' ? rb.content : {};
    var types = Object.keys(content);
    if (!types.length) {
      children.push(h('div', { class: 'empty-inline' }, 'No content schema declared.'));
    } else {
      types.forEach(function (type) {
        children.push(renderMediaBlock(type, content[type] || {}));
      });
    }
    return h('section', { class: 'card' }, children);
  }

  function renderMediaBlock(type, media) {
    var body = h('div', { class: 'media-body' });
    var ex = getMediaExample(media);
    if (media.schema) {
      body.appendChild(renderSchema(media.schema, { depth: 0, stack: [], skipSchemaExample: !!ex }));
    } else {
      body.appendChild(h('div', { class: 'empty-inline' }, 'No schema declared.'));
    }
    if (ex && ex.value !== undefined) {
      body.appendChild(h('div', { class: 'code-label' }, ex.generated ? 'Example (generated from schema)' : 'Example'));
      body.appendChild(codeBlock(fmtJson(ex.value), true));
    }
    return h('div', { class: 'media-block' },
      h('div', { class: 'media-type' }, h('span', null, type)),
      body
    );
  }

  function statusClass(code) {
    var c = String(code);
    if (/^2/.test(c)) return 'status-2xx';
    if (/^3/.test(c)) return 'status-3xx';
    if (/^4/.test(c)) return 'status-4xx';
    if (/^5/.test(c)) return 'status-5xx';
    return 'status-other';
  }

  function renderResponsesCard(responses) {
    var keys = Object.keys(responses || {}).sort(function (a, b) {
      if (a === 'default') return 1;
      if (b === 'default') return -1;
      var na = parseInt(a, 10);
      var nb = parseInt(b, 10);
      if (!isNaN(na) && !isNaN(nb)) return na - nb;
      return String(a).localeCompare(String(b));
    });

    var cards = keys.map(function (code) {
      var resp = deref(responses[code]) || {};
      var head = h('div', { class: 'response-head' },
        h('span', { class: 'status-badge ' + statusClass(code) }, code),
        h('div', { class: 'response-desc' },
          resp.description ? mdNode(resp.description) : h('span', { class: 'muted' }, 'Response')
        )
      );
      var body = h('div', { class: 'response-body' });

      var headers = resp.headers && typeof resp.headers === 'object' ? Object.keys(resp.headers) : [];
      if (headers.length) {
        body.appendChild(h('div', { class: 'subsection-title' }, 'Headers'));
        var headerRows = headers.map(function (hn) {
          var hv = deref(resp.headers[hn]) || {};
          var hs = hv.schema ? (deref(hv.schema) || {}) : {};
          var typeCell = h('td', null, h('span', { class: 'type-chip' }, schemaTypeLabel(hs) || 'any'));
          if ('example' in hs) {
            typeCell.appendChild(h('div', { class: 'meta-line' }, h('span', { class: 'pill' }, 'example: ' + fmtCompact(hs.example))));
          }
          var descCell = h('td', { class: 'param-desc' });
          if (hv.required) descCell.appendChild(h('div', null, h('span', { class: 'badge badge-required' }, 'required')));
          var desc = hv.description || hs.description;
          if (desc) descCell.appendChild(mdNode(desc));
          return h('tr', null,
            h('td', null, h('span', { class: 'param-name' }, hn)),
            typeCell,
            descCell
          );
        });
        body.appendChild(h('div', { class: 'table-wrap' },
          h('table', { class: 'params-table headers-table' },
            h('thead', null, h('tr', null,
              h('th', null, 'Header'),
              h('th', null, 'Type'),
              h('th', null, 'Description')
            )),
            h('tbody', null, headerRows)
          )
        ));
      }

      var content = resp.content && typeof resp.content === 'object' ? resp.content : {};
      var types = Object.keys(content);
      if (types.length) {
        types.forEach(function (type) {
          body.appendChild(renderMediaBlock(type, content[type] || {}));
        });
      } else if (!headers.length) {
        body.appendChild(h('div', { class: 'empty-inline' }, 'No response body.'));
      }

      return h('div', { class: 'response' }, head, body);
    });

    return h('section', { class: 'card' },
      h('h2', { class: 'section-heading' },
        h('span', null, 'Responses'),
        h('span', { class: 'muted' }, String(keys.length))
      ),
      cards.length ? cards : h('div', { class: 'empty-inline' }, 'No responses declared.')
    );
  }

  function codeBlock(text, withCopy) {
    var wrap = h('div', { class: 'code-wrap' });
    wrap.appendChild(h('pre', null, h('code', null, text)));
    if (withCopy) {
      var btn = h('button', { class: 'copy-btn', type: 'button', 'aria-label': 'Copy code' }, 'Copy');
      btn.addEventListener('click', function () { copyText(text, btn); });
      wrap.appendChild(btn);
    }
    return wrap;
  }

  function copyText(text, btn) {
    function done(ok) {
      if (!btn) return;
      if (!btn.dataset.label) btn.dataset.label = btn.textContent;
      btn.textContent = ok ? 'Copied!' : 'Copy failed';
      btn.classList.toggle('copied', ok);
      setTimeout(function () {
        btn.textContent = btn.dataset.label;
        btn.classList.remove('copied');
      }, 1400);
    }
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(function () { done(true); }, function () { done(fallbackCopy(text)); });
    } else {
      done(fallbackCopy(text));
    }
  }

  function fallbackCopy(text) {
    try {
      var ta = document.createElement('textarea');
      ta.value = text;
      ta.setAttribute('readonly', '');
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      var ok = document.execCommand('copy');
      document.body.removeChild(ta);
      return ok;
    } catch (e) {
      return false;
    }
  }

  /* ---------- schema viewer ---------- */

  function fmtCompact(value) {
    if (typeof value === 'string') return value;
    try {
      return JSON.stringify(value);
    } catch (e) {
      return String(value);
    }
  }

  function schemaTypeLabel(schema) {
    if (!schema || typeof schema !== 'object') return '';
    if (typeof schema.type === 'string') return schema.type;
    if (Array.isArray(schema.type)) return schema.type.join(' | ');
    if (Array.isArray(schema.oneOf)) return 'oneOf';
    if (Array.isArray(schema.anyOf)) return 'anyOf';
    if (Array.isArray(schema.allOf)) return 'allOf';
    if (schema.properties) return 'object';
    if (schema.items) return 'array';
    if (Array.isArray(schema.enum)) return 'enum';
    if (typeof schema.$ref === 'string') return refName(schema.$ref) || 'ref';
    return '';
  }

  function isComplexSchema(schema) {
    if (!schema || typeof schema !== 'object') return false;
    if (schema.properties && Object.keys(schema.properties).length) return true;
    if (schema.items) return true;
    if (Array.isArray(schema.allOf) && schema.allOf.length) return true;
    if (Array.isArray(schema.oneOf) && schema.oneOf.length) return true;
    if (Array.isArray(schema.anyOf) && schema.anyOf.length) return true;
    if (schema.additionalProperties && typeof schema.additionalProperties === 'object') return true;
    return false;
  }

  function schemaConstraints(schema) {
    var out = [];
    if (!schema || typeof schema !== 'object') return out;
    function add(label, value) {
      out.push(h('span', { class: 'pill' }, label + ': ' + fmtCompact(value)));
    }
    if (schema.format) add('format', schema.format);
    if (Object.prototype.hasOwnProperty.call(schema, 'const')) add('const', schema.const);
    if (Array.isArray(schema.enum)) {
      out.push(h('span', { class: 'enum-list' }, schema.enum.map(function (v) {
        return h('span', { class: 'pill' }, fmtCompact(v));
      })));
    }
    if (Object.prototype.hasOwnProperty.call(schema, 'default')) add('default', schema.default);
    ['minimum', 'maximum', 'exclusiveMinimum', 'exclusiveMaximum', 'multipleOf',
     'minLength', 'maxLength', 'pattern', 'minItems', 'maxItems', 'uniqueItems',
     'minProperties', 'maxProperties'].forEach(function (key) {
      if (Object.prototype.hasOwnProperty.call(schema, key)) add(key, schema[key]);
    });
    return out;
  }

  function renderSchema(schema, options) {
    options = options || {};
    var depth = options.depth || 0;
    var stack = options.stack || [];
    var block = h('div', { class: 'schema-block' + (options.nested ? ' nested' : '') });

    if (!schema || typeof schema !== 'object') {
      block.appendChild(h('span', { class: 'empty-inline' }, 'No schema'));
      return block;
    }

    var displayName = options.name || null;
    var ref = typeof schema.$ref === 'string' ? schema.$ref : null;
    var target = schema;

    if (ref) {
      var name = refName(ref) || ref;
      if (!displayName) displayName = name;
      if (stack.indexOf(ref) !== -1) {
        block.appendChild(h('div', { class: 'schema-head' },
          h('span', { class: 'schema-name' }, displayName),
          h('span', { class: 'schema-ref' }, 'recursive reference')
        ));
        return block;
      }
      var resolved = resolveRef(ref);
      if (!resolved) {
        block.appendChild(h('div', { class: 'schema-head' },
          h('span', { class: 'schema-name' }, displayName),
          h('span', { class: 'schema-ref' }, ref)
        ));
        return block;
      }
      stack = stack.concat([ref]);
      target = resolved;
    }

    var typeLabel = schemaTypeLabel(target);
    var head = h('div', { class: 'schema-head' });
    if (displayName) head.appendChild(h('span', { class: 'schema-name' }, displayName));
    if (typeLabel) head.appendChild(h('span', { class: 'type-chip' }, typeLabel));
    if (target.nullable === true) head.appendChild(h('span', { class: 'pill' }, 'nullable'));
    if (target.deprecated) head.appendChild(h('span', { class: 'badge badge-deprecated' }, 'deprecated'));
    if (target.readOnly) head.appendChild(h('span', { class: 'pill' }, 'read-only'));
    if (target.writeOnly) head.appendChild(h('span', { class: 'pill' }, 'write-only'));
    block.appendChild(head);

    if (target.title && target.title !== displayName) {
      block.appendChild(h('div', { class: 'schema-desc small' }, 'Title: ' + target.title));
    }
    if (target.description) {
      block.appendChild(h('div', { class: 'schema-desc' }, mdNode(target.description)));
    }
    var constraints = schemaConstraints(target);
    if (constraints.length) {
      block.appendChild(h('div', { class: 'schema-constraints' }, constraints));
    }

    if (depth > 6) {
      block.appendChild(h('div', { class: 'schema-desc small' }, 'Nested schema too deep to display further.'));
      return block;
    }

    ['allOf', 'oneOf', 'anyOf'].forEach(function (key) {
      if (!Array.isArray(target[key]) || !target[key].length) return;
      var details = h('details', {
        class: 'schema-expand',
        open: key === 'allOf' ? true : null
      });
      details.appendChild(h('summary', null, key + ' (' + target[key].length + ')'));
      target[key].forEach(function (sub) {
        var subName = sub && typeof sub.$ref === 'string' ? refName(sub.$ref) : null;
        details.appendChild(renderSchema(sub, { name: subName, depth: depth + 1, stack: stack, nested: true }));
      });
      block.appendChild(details);
    });

    var props = target.properties && typeof target.properties === 'object' ? Object.keys(target.properties) : [];
    if (props.length) {
      var required = Array.isArray(target.required) ? target.required : [];
      var rows = props.map(function (propName) {
        var prop = target.properties[propName] || {};
        var propRef = typeof prop.$ref === 'string' ? prop.$ref : null;
        var propTarget = deref(prop) || {};

        var nameCell = h('td', null, h('span', { class: 'param-name' }, propName));
        if (required.indexOf(propName) !== -1) {
          nameCell.appendChild(h('span', { class: 'badge badge-required', style: 'margin-left:6px' }, 'required'));
        }

        var typeCell = h('td', { class: 'param-type-cell' },
          h('span', { class: 'type-chip' }, schemaTypeLabel(propTarget) || 'any')
        );
        var bits = [];
        if (propTarget.format) bits.push(h('span', { class: 'pill' }, propTarget.format));
        if (Object.prototype.hasOwnProperty.call(propTarget, 'default')) {
          bits.push(h('span', { class: 'pill' }, 'default: ' + fmtCompact(propTarget.default)));
        }
        if (Array.isArray(propTarget.enum)) {
          bits.push(h('span', { class: 'enum-list' }, propTarget.enum.map(function (v) {
            return h('span', { class: 'pill' }, fmtCompact(v));
          })));
        }
        if (Object.prototype.hasOwnProperty.call(propTarget, 'example')) {
          bits.push(h('span', { class: 'pill' }, 'example: ' + fmtCompact(propTarget.example)));
        }
        if (Array.isArray(propTarget.required) && propTarget.required.length) {
          bits.push(h('span', { class: 'muted small' }, 'required fields: ' + propTarget.required.join(', ')));
        }
        if (bits.length) typeCell.appendChild(h('div', { class: 'meta-line' }, bits));

        var descCell = h('td', { class: 'param-desc' });
        if (propTarget.description) descCell.appendChild(mdNode(propTarget.description));
        if (propTarget.nullable === true) {
          descCell.appendChild(h('div', { class: 'meta-line' }, h('span', { class: 'pill' }, 'nullable')));
        }
        if (isComplexSchema(propTarget)) {
          var expand = h('details', { class: 'param-expand' });
          expand.appendChild(h('summary', null, 'Show schema'));
          var nestedOpts = { depth: depth + 1, stack: stack, nested: true };
          if (propRef) nestedOpts.name = refName(propRef);
          expand.appendChild(renderSchema(prop, nestedOpts));
          descCell.appendChild(expand);
        }
        return h('tr', null, nameCell, typeCell, descCell);
      });
      block.appendChild(h('div', { class: 'table-wrap' },
        h('table', { class: 'schema-table' },
          h('thead', null, h('tr', null,
            h('th', null, 'Property'),
            h('th', null, 'Type'),
            h('th', null, 'Description')
          )),
          h('tbody', null, rows)
        )
      ));
    }

    if (target.items && typeof target.items === 'object') {
      var itemDetails = h('details', { class: 'schema-expand', open: depth < 2 ? true : null });
      itemDetails.appendChild(h('summary', null, 'Array items'));
      var itemRefName = target.items.$ref ? refName(target.items.$ref) : null;
      itemDetails.appendChild(renderSchema(target.items, {
        name: itemRefName,
        depth: depth + 1,
        stack: stack,
        nested: true
      }));
      block.appendChild(itemDetails);
    }

    if (target.additionalProperties && typeof target.additionalProperties === 'object') {
      var apDetails = h('details', { class: 'schema-expand' });
      apDetails.appendChild(h('summary', null, 'Additional properties'));
      apDetails.appendChild(renderSchema(target.additionalProperties, {
        depth: depth + 1,
        stack: stack,
        nested: true
      }));
      block.appendChild(apDetails);
    } else if (target.additionalProperties === true && !props.length && typeLabel === 'object') {
      block.appendChild(h('div', { class: 'schema-desc small' }, 'Additional properties allowed.'));
    }

    if (!options.skipSchemaExample && Object.prototype.hasOwnProperty.call(target, 'example')) {
      block.appendChild(h('div', { class: 'code-label' }, 'Schema example'));
      block.appendChild(codeBlock(fmtJson(target.example), true));
    }

    return block;
  }

  /* ---------- examples ---------- */

  function findSchemaExample(schema, stack) {
    if (!schema || typeof schema !== 'object') return undefined;
    stack = stack || [];
    if (typeof schema.$ref === 'string') {
      if (stack.indexOf(schema.$ref) !== -1) return undefined;
      var resolved = resolveRef(schema.$ref);
      if (!resolved) return undefined;
      return findSchemaExample(resolved, stack.concat([schema.$ref]));
    }
    if (Object.prototype.hasOwnProperty.call(schema, 'example')) return { value: schema.example };
    if (Array.isArray(schema.examples) && schema.examples.length) return { value: schema.examples[0] };
    var combos = ['allOf', 'oneOf', 'anyOf'];
    for (var i = 0; i < combos.length; i++) {
      var arr = schema[combos[i]];
      if (Array.isArray(arr)) {
        for (var j = 0; j < arr.length; j++) {
          var found = findSchemaExample(arr[j], stack);
          if (found) return found;
        }
      }
    }
    return undefined;
  }

  function getMediaExample(media) {
    if (!media || typeof media !== 'object') return null;
    if (Object.prototype.hasOwnProperty.call(media, 'example')) {
      return { value: media.example, generated: false };
    }
    if (media.examples && typeof media.examples === 'object' && !Array.isArray(media.examples)) {
      var names = Object.keys(media.examples);
      if (names.length) {
        var exObj = media.examples[names[0]];
        if (exObj && exObj.$ref) exObj = deref(exObj) || exObj;
        if (exObj && typeof exObj === 'object' && Object.prototype.hasOwnProperty.call(exObj, 'value')) {
          return { value: exObj.value, generated: false };
        }
      }
    }
    if (media.schema) {
      var found = findSchemaExample(media.schema, []);
      if (found) return { value: found.value, generated: false };
      var sample = sampleFromSchema(media.schema, [], 0);
      if (sample !== undefined) return { value: sample, generated: true };
    }
    return null;
  }

  function sampleFromSchema(schema, stack, depth) {
    depth = depth || 0;
    stack = stack || [];
    if (!schema || typeof schema !== 'object' || depth > 12) return undefined;
    if (typeof schema.$ref === 'string') {
      if (stack.indexOf(schema.$ref) !== -1) return null;
      var resolved = resolveRef(schema.$ref);
      if (!resolved) return null;
      return sampleFromSchema(resolved, stack.concat([schema.$ref]), depth + 1);
    }
    if (Object.prototype.hasOwnProperty.call(schema, 'example')) return schema.example;
    if (Array.isArray(schema.examples) && schema.examples.length) return schema.examples[0];
    if (Object.prototype.hasOwnProperty.call(schema, 'default')) return schema.default;
    if (Array.isArray(schema.enum) && schema.enum.length) return schema.enum[0];
    if (Array.isArray(schema.oneOf) && schema.oneOf.length) {
      return sampleFromSchema(schema.oneOf[0], stack, depth + 1);
    }
    if (Array.isArray(schema.anyOf) && schema.anyOf.length) {
      return sampleFromSchema(schema.anyOf[0], stack, depth + 1);
    }

    var base = null;
    if (Array.isArray(schema.allOf) && schema.allOf.length) {
      var merged = {};
      var hasMerged = false;
      schema.allOf.forEach(function (sub) {
        var sample = sampleFromSchema(sub, stack, depth + 1);
        if (sample && typeof sample === 'object' && !Array.isArray(sample)) {
          Object.assign(merged, sample);
          hasMerged = true;
        }
      });
      if (hasMerged) base = merged;
    }

    var type = schema.type;
    if (Array.isArray(type)) {
      type = type.find(function (t) { return t !== 'null'; }) || type[0];
    }
    if (!type) {
      if (schema.properties) type = 'object';
      else if (schema.items) type = 'array';
      else if (base !== null) return base;
      else return null;
    }

    if (type === 'object') {
      var obj = base && typeof base === 'object' && !Array.isArray(base) ? Object.assign({}, base) : {};
      var props = schema.properties || {};
      Object.keys(props).forEach(function (key) {
        var value = sampleFromSchema(props[key], stack, depth + 1);
        if (value !== undefined) obj[key] = value;
      });
      if (!Object.keys(props).length && schema.additionalProperties &&
          typeof schema.additionalProperties === 'object') {
        obj.key = sampleFromSchema(schema.additionalProperties, stack, depth + 1);
      }
      return obj;
    }
    if (type === 'array') {
      return schema.items ? [sampleFromSchema(schema.items, stack, depth + 1)] : [];
    }
    if (type === 'integer' || type === 'number') return 0;
    if (type === 'boolean') return true;
    if (type === 'string') {
      if (schema.format === 'date-time') return '2026-01-01T00:00:00Z';
      if (schema.format === 'date') return '2026-01-01';
      if (schema.format === 'uri' || schema.format === 'url') return 'https://example.com';
      if (schema.format === 'email') return 'user@example.com';
      return 'string';
    }
    if (type === 'null') return null;
    return base !== null ? base : null;
  }
})();

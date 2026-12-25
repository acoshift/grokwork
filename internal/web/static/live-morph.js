// htmx extension: hx-swap="morph" patches a live region in place.
//
// A running session refreshes its region every 2s (the elapsed clock alone is
// enough). innerHTML rebuilds every node each time, which flashes, restarts
// animations, reloads images, and drops the reader's text selection. This walks
// old and new trees together and touches only what differs.
(function () {
  // htmx captures these when it processes a node, so an element whose value
  // changed must be replaced: patched in place it would keep the old target.
  function wired(name) {
    return name === "href" || name === "action" || name === "method" ||
      name === "target" || name === "type" || name.indexOf("hx-") === 0;
  }

  function sameWiring(a, b) {
    function covers(x, y) {
      for (var i = 0; i < x.attributes.length; i++) {
        var at = x.attributes[i];
        if (wired(at.name) && y.getAttribute(at.name) !== at.value) return false;
      }
      return true;
    }
    return covers(a, b) && covers(b, a);
  }

  // Not node.id: a form with a field named "id" returns the field.
  function idOf(n) {
    return (n.nodeType === 1 && n.getAttribute("id")) || "";
  }

  function matches(from, to) {
    if (from.nodeType !== to.nodeType || from.nodeName !== to.nodeName) return false;
    if (from.nodeType !== 1) return true;
    return idOf(from) === idOf(to) && sameWiring(from, to);
  }

  function patchText(from, to) {
    var a = from.data, b = to.data;
    if (a === b) return;
    // Streamed text mostly grows: appending keeps a selection inside it.
    if (b.indexOf(a) === 0) from.appendData(b.slice(a.length));
    else from.data = b;
  }

  function patchAttrs(from, to) {
    var i, name;
    // <details open> belongs to the reader once the page is up.
    var keepOpen = from.nodeName === "DETAILS";
    for (i = from.attributes.length - 1; i >= 0; i--) {
      name = from.attributes[i].name;
      if (!to.hasAttribute(name) && !(keepOpen && name === "open")) from.removeAttribute(name);
    }
    for (i = 0; i < to.attributes.length; i++) {
      name = to.attributes[i].name;
      if (keepOpen && name === "open") continue;
      if (from.getAttribute(name) !== to.attributes[i].value) from.setAttribute(name, to.attributes[i].value);
    }
  }

  function patchNode(from, to, added) {
    if (from.nodeType !== 1) { patchText(from, to); return; }
    // A submit button in flight keeps its disabled/spinner state.
    if (from.hasAttribute("data-was-enabled")) return;
    if (from.isEqualNode(to)) return;
    patchAttrs(from, to);
    patchChildren(from, to, added);
  }

  function patchChildren(from, to, added) {
    var next = Array.prototype.slice.call(to.childNodes);
    var wanted = Object.create(null), have = Object.create(null);
    next.forEach(function (n) { if (idOf(n)) wanted[idOf(n)] = true; });
    Array.prototype.forEach.call(from.childNodes, function (n) { if (idOf(n) && !have[idOf(n)]) have[idOf(n)] = n; });

    var cur = from.firstChild;
    next.forEach(function (n, i) {
      // Old nodes whose id is gone would otherwise block the ones after them.
      while (cur && idOf(cur) && !wanted[idOf(cur)]) {
        var gone = cur;
        cur = cur.nextSibling;
        from.removeChild(gone);
      }
      var id = idOf(n);
      var hit = id ? have[id] : cur;
      if (id) delete have[id]; // a repeated id must not claim the same node twice
      if (hit && hit.parentNode === from && matches(hit, n)) {
        // Without ids, a prepended item (newest first) would shift every later
        // one by a slot. If the old node is the next item unchanged, insert.
        var later = n.nodeType === 1 && !id && !hit.isEqualNode(n) && nextElement(next, i);
        if (!(later && hit.isEqualNode(later))) {
          if (hit === cur) cur = cur.nextSibling;
          else from.insertBefore(hit, cur);
          patchNode(hit, n, added);
          return;
        }
      }
      from.insertBefore(n, cur);
      if (n.nodeType === 1) added.push(n);
    });
    while (cur) {
      var rest = cur;
      cur = cur.nextSibling;
      from.removeChild(rest);
    }
  }

  function nextElement(list, i) {
    for (i++; i < list.length; i++) if (list[i].nodeType === 1) return list[i];
    return null;
  }

  htmx.defineExtension("live-morph", {
    handleSwap: function (style, target, fragment) {
      if (style !== "morph") return false;
      var added = [];
      patchChildren(target, fragment, added);
      return added; // htmx processes only these; kept nodes stay wired.
    }
  });
})();

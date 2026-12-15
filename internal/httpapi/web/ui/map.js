// BoxMap draws the container tree. Only the rows inside the viewport exist.
// A later sample of the scroll reuses those nodes instead of building the list again.
var BoxMap = (function () {
  var rowHeight = 32;
  var overscan = 4;

  function range(total, scrollTop, viewHeight) {
    if (total <= 0 || viewHeight <= 0) {
      return { start: 0, end: 0 };
    }
    var start = Math.floor(scrollTop / rowHeight) - overscan;
    if (start < 0) start = 0;
    if (start > total) start = total;
    var count = Math.ceil(viewHeight / rowHeight) + overscan * 2;
    var end = start + count;
    if (end > total) end = total;
    if (start > end) start = end;
    return { start: start, end: end };
  }

  function cell(parent, className) {
    var el = document.createElement("span");
    el.className = className;
    parent.appendChild(el);
    return el;
  }

  function render(host, boxes, scrollTop, viewHeight) {
    var list = boxes || [];
    var span = range(list.length, scrollTop || 0, viewHeight || 0);
    var need = span.end - span.start;
    var rows = host._rows;
    if (!rows) {
      rows = [];
      host._rows = rows;
    }
    while (rows.length < need) {
      var el = document.createElement("div");
      el.className = "box-row";
      el._type = cell(el, "box-type");
      el._off = cell(el, "box-off");
      el._size = cell(el, "box-size");
      host.appendChild(el);
      rows.push(el);
    }
    while (rows.length > need) {
      var extra = rows.pop();
      if (extra && extra.parentNode === host) host.removeChild(extra);
    }
    for (var i = 0; i < need; i++) {
      var box = list[span.start + i] || {};
      var row = rows[i];
      var type = box.type || "";
      var offset = box.offset || 0;
      var size = box.size || 0;
      if (row._type.textContent !== type) row._type.textContent = type;
      var offsetText = String(offset);
      if (row._off.textContent !== offsetText) row._off.textContent = offsetText;
      var sizeText = String(size);
      if (row._size.textContent !== sizeText) row._size.textContent = sizeText;
      var pad = (box.depth || 0) * 16;
      if (row._pad !== pad) {
        row._type.style.paddingLeft = pad + "px";
        row._pad = pad;
      }
      var top = (span.start + i) * rowHeight;
      if (row._top !== top) {
        row.style.position = "absolute";
        row.style.left = "0";
        row.style.right = "0";
        row.style.height = rowHeight + "px";
        row.style.top = top + "px";
        row._top = top;
      }
    }
    var height = list.length * rowHeight;
    if (host._height !== height) {
      host.style.position = "relative";
      host.style.height = height + "px";
      host._height = height;
    }
    return host.childNodes.length;
  }

  return { rowHeight: rowHeight, render: render };
})();

package httpapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

// TestBoxMapWindowStaysBounded builds a box list large enough that one DOM
// row per box would be the wrong shape, then checks the rendered row count
// stays bounded. A second call, one row further down, must reuse those rows.
func TestBoxMapWindowStaysBounded(t *testing.T) {
	root := moduleRoot(t)
	src, err := os.ReadFile(filepath.Join(root, "web", "ui", "map.js"))
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := os.ReadFile(filepath.Join(root, "internal", "httpapi", "web", "ui", "map.js"))
	if err != nil {
		t.Fatal(err)
	}
	if string(src) != string(embedded) {
		t.Fatal("map.js copies differ")
	}

	vm := goja.New()
	prog := fakeBoxDOM + string(src) + `
var total = 12000;
var boxes = [];
for (var i = 0; i < total; i++) {
  boxes.push({ type: "free", offset: i * 16, size: 16, depth: i % 5 });
}
var host = new Element();
var view = 240;
var first = BoxMap.render(host, boxes, 0, view);
var createdOnce = document.created;
var second = BoxMap.render(host, boxes, BoxMap.rowHeight * 10, view);
var sample = host.childNodes[0];
var text = "";
if (sample && sample.childNodes) {
  for (var c = 0; c < sample.childNodes.length; c++) {
    text += String(sample.childNodes[c].textContent) + " ";
  }
}
var probe = {
  first: first,
  second: second,
  createdOnce: createdOnce,
  created: document.created,
  children: host.childNodes.length,
  total: total,
  text: text
};
`
	if _, err := vm.RunString(prog); err != nil {
		t.Fatal(err)
	}
	got := vm.Get("probe").ToObject(vm)
	num := func(key string) int {
		t.Helper()
		v := got.Get(key)
		n, ok := v.Export().(int64)
		if !ok {
			t.Fatalf("%s = %#v", key, v.Export())
		}
		return int(n)
	}
	total := num("total")
	first := num("first")
	second := num("second")
	children := num("children")
	createdOnce := num("createdOnce")
	created := num("created")
	const bound = 40
	if total < 10000 {
		t.Fatalf("list %d is too small to show windowing", total)
	}
	if first < 1 || first > bound || second < 1 || second > bound || children < 1 || children > bound {
		t.Fatalf("rendered rows first=%d second=%d children=%d, want 1..%d for %d boxes", first, second, children, bound, total)
	}
	if created != createdOnce {
		t.Fatalf("scroll rebuilt the tree: created %d then %d", createdOnce, created)
	}
	if created > bound*4 {
		t.Fatalf("created %d elements for %d boxes", created, total)
	}
	text := got.Get("text").String()
	if !strings.Contains(text, "free") || !strings.Contains(text, "16") {
		t.Fatalf("visible row %q", text)
	}
}

const fakeBoxDOM = `
function Element() {
  this.childNodes = [];
  this.style = {};
  this.parentNode = null;
  this.textContent = "";
}
Element.prototype.appendChild = function(el) {
  el.parentNode = this;
  this.childNodes.push(el);
  return el;
};
Element.prototype.removeChild = function(el) {
  var next = [];
  for (var i = 0; i < this.childNodes.length; i++) {
    if (this.childNodes[i] !== el) next.push(this.childNodes[i]);
  }
  this.childNodes = next;
  el.parentNode = null;
  return el;
};
var document = {
  created: 0,
  createElement: function() {
    document.created++;
    return new Element();
  }
};
`

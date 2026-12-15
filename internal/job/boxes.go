package job

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/deepch/mp4-recovery-tools/internal/boxtree"
)

func outlineFile(path string) []Box {
	boxes := []Box{}
	f, err := os.Open(path)
	if err != nil {
		return boxes
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return boxes
	}
	tree, err := boxtree.Walk(f, info.Size(), boxtree.Options{})
	if tree == nil || (err != nil && len(tree.Root) == 0) {
		return boxes
	}
	return flattenBoxes(tree.Root, 0, boxes)
}

func flattenBoxes(nodes []*boxtree.Node, depth int, out []Box) []Box {
	for _, n := range nodes {
		if n == nil {
			continue
		}
		out = append(out, Box{
			Type:   boxType(n.FourCC),
			Offset: n.Offset,
			Size:   boxSize(n),
			Depth:  depth,
		})
		out = flattenBoxes(n.Children, depth+1, out)
	}
	return out
}

func boxType(b [4]byte) string {
	out := make([]byte, 4)
	for i, c := range b {
		if c < 0x20 || c > 0x7e {
			out[i] = '.'
			continue
		}
		out[i] = c
	}
	return string(out)
}

func boxSize(n *boxtree.Node) int64 {
	if n.Actual > 0 {
		return n.Actual
	}
	if n.Declared > 0 {
		return n.Declared
	}
	if n.HeaderLen > 0 {
		return int64(n.HeaderLen)
	}
	return 0
}

func saveBoxes(dir string, boxes []Box) error {
	if boxes == nil {
		boxes = []Box{}
	}
	raw, err := json.Marshal(boxes)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "boxes.json"), raw, 0600)
}

func loadBoxes(dir string) []Box {
	raw, err := os.ReadFile(filepath.Join(dir, "boxes.json"))
	if err != nil {
		return nil
	}
	var boxes []Box
	if err := json.Unmarshal(raw, &boxes); err != nil {
		return nil
	}
	return boxes
}

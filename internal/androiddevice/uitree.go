package androiddevice

import (
	"encoding/xml"
	"fmt"
	"math"
	"strings"
)

// Element is a view on screen, from uiautomator's dump: its class, label
// (content description, else text), text, resource id and frame, in points
// (pixels / scale), as taps take them.
type Element struct {
	Type       string     `json:"type"`
	Label      string     `json:"label,omitempty"`
	Value      string     `json:"value,omitempty"`
	ID         string     `json:"identifier,omitempty"`
	Package    string     `json:"package,omitempty"`
	Frame      [4]float64 `json:"frame"` // x, y, width, height
	Enabled    bool       `json:"enabled"`
	Selected   bool       `json:"selected,omitempty"`
	Focused    bool       `json:"focused,omitempty"`
	Clickable  bool       `json:"clickable,omitempty"`
	Scrollable bool       `json:"scrollable,omitempty"`
	Children   []*Element `json:"children,omitempty"`
}

type uiNode struct {
	Class      string   `xml:"class,attr"`
	Text       string   `xml:"text,attr"`
	Desc       string   `xml:"content-desc,attr"`
	ResourceID string   `xml:"resource-id,attr"`
	Package    string   `xml:"package,attr"`
	Bounds     string   `xml:"bounds,attr"`
	Enabled    string   `xml:"enabled,attr"`
	Selected   string   `xml:"selected,attr"`
	Focused    string   `xml:"focused,attr"`
	Clickable  string   `xml:"clickable,attr"`
	Scrollable string   `xml:"scrollable,attr"`
	Children   []uiNode `xml:"node"`
}

// ParseUI reads uiautomator's dump into elements, frames in points.
func ParseUI(dump string, scale float64) ([]*Element, error) {
	var h struct {
		Nodes []uiNode `xml:"node"`
	}
	if err := xml.Unmarshal([]byte(dump), &h); err != nil {
		return nil, fmt.Errorf("uiautomator: %v", err)
	}
	if scale <= 0 {
		scale = 1
	}
	var conv func(n uiNode) *Element
	conv = func(n uiNode) *Element {
		e := &Element{Type: shortClass(n.Class), Label: n.Desc, Value: n.Text, ID: n.ResourceID, Package: n.Package,
			Enabled: n.Enabled != "false", Selected: n.Selected == "true", Focused: n.Focused == "true",
			Clickable: n.Clickable == "true", Scrollable: n.Scrollable == "true"}
		if e.Label == "" {
			e.Label = n.Text
		}
		var x1, y1, x2, y2 float64
		if _, err := fmt.Sscanf(n.Bounds, "[%g,%g][%g,%g]", &x1, &y1, &x2, &y2); err == nil {
			r := func(v float64) float64 { return math.Round(v/scale*10) / 10 }
			e.Frame = [4]float64{r(x1), r(y1), r(x2 - x1), r(y2 - y1)}
		}
		for _, c := range n.Children {
			e.Children = append(e.Children, conv(c))
		}
		return e
	}
	var out []*Element
	for _, n := range h.Nodes {
		out = append(out, conv(n))
	}
	return out, nil
}

// shortClass is a view's class without its package: "Button".
func shortClass(c string) string {
	if i := strings.LastIndex(c, "."); i >= 0 {
		return c[i+1:]
	}
	return c
}

// ElementAt is the innermost element at a point (in points), without its
// children; nil if none.
func ElementAt(roots []*Element, x, y float64) *Element {
	var found *Element
	var walk func(es []*Element)
	walk = func(es []*Element) {
		for _, e := range es {
			f := e.Frame
			if x >= f[0] && y >= f[1] && x < f[0]+f[2] && y < f[1]+f[3] {
				found = e
				walk(e.Children)
			}
		}
	}
	walk(roots)
	if found == nil {
		return nil
	}
	c := *found
	c.Children = nil
	return &c
}

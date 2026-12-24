package dieza

import (
	"encoding/xml"
	"fmt"
	"strings"
)

// ------------------------------------------------------------------ grand staff merge

type xmlNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Content string     `xml:",chardata"`
	Nodes   []*xmlNode `xml:",any"`
}

func parsePart(body string) (*xmlNode, error) {
	var root xmlNode
	err := xml.Unmarshal([]byte("<part>"+body+"</part>"), &root)
	return &root, err
}

func (n *xmlNode) render(b *strings.Builder) {
	b.WriteString("<" + n.XMLName.Local)
	for _, a := range n.Attrs {
		fmt.Fprintf(b, ` %s="%s"`, a.Name.Local, escape(a.Value))
	}
	if len(n.Nodes) == 0 && n.Content == "" {
		b.WriteString("/>")
		return
	}
	b.WriteString(">")
	b.WriteString(escape(n.Content))
	for _, c := range n.Nodes {
		c.render(b)
	}
	b.WriteString("</" + n.XMLName.Local + ">")
}

func (n *xmlNode) find(name string) *xmlNode {
	for _, c := range n.Nodes {
		if c.XMLName.Local == name {
			return c
		}
	}
	return nil
}

func (n *xmlNode) findAll(name string) []*xmlNode {
	var out []*xmlNode
	var walk func(x *xmlNode)
	walk = func(x *xmlNode) {
		for _, c := range x.Nodes {
			if c.XMLName.Local == name {
				out = append(out, c)
			}
			walk(c)
		}
	}
	walk(n)
	return out
}

func (n *xmlNode) remove(c *xmlNode) {
	for i, x := range n.Nodes {
		if x == c {
			n.Nodes = append(n.Nodes[:i], n.Nodes[i+1:]...)
			return
		}
	}
}

func (n *xmlNode) putStaff(no int) {
	idx := len(n.Nodes)
	if n.XMLName.Local == "note" {
		for i, c := range n.Nodes {
			switch c.XMLName.Local {
			case "beam", "notations", "lyric", "play":
				idx = i
			}
			if idx == i {
				break
			}
		}
	} else {
		for i, c := range n.Nodes {
			if c.XMLName.Local == "sound" {
				idx = i
				break
			}
		}
	}
	st := &xmlNode{XMLName: xml.Name{Local: "staff"}, Content: fmt.Sprint(no)}
	n.Nodes = append(n.Nodes[:idx], append([]*xmlNode{st}, n.Nodes[idx:]...)...)
}

func measureLength(m *xmlNode) int {
	pos, mx := 0, 0
	for _, c := range m.Nodes {
		switch c.XMLName.Local {
		case "note":
			if c.find("chord") == nil {
				dur := 0
				if d := c.find("duration"); d != nil {
					fmt.Sscanf(d.Content, "%d", &dur)
				}
				pos += dur
				if pos > mx {
					mx = pos
				}
			}
		case "backup":
			dur := 0
			if d := c.find("duration"); d != nil {
				fmt.Sscanf(d.Content, "%d", &dur)
			}
			pos -= dur
		case "forward":
			dur := 0
			if d := c.find("duration"); d != nil {
				fmt.Sscanf(d.Content, "%d", &dur)
			}
			pos += dur
			if pos > mx {
				mx = pos
			}
		}
	}
	return mx
}

func mergeGrandStaff(aBody, bBody string) string {
	A, err1 := parsePart(aBody)
	B, err2 := parsePart(bBody)
	if err1 != nil || err2 != nil {
		return aBody + bBody
	}
	ma := A.findAll("measure")
	mb := B.findAll("measure")
	var out strings.Builder
	for i := 0; i < len(ma) && i < len(mb); i++ {
		at := ma[i].find("attributes")
		bt := mb[i].find("attributes")
		if at != nil {
			if i == 0 {
				kids := at.Nodes
				idx := len(kids)
				for j, c := range kids {
					switch c.XMLName.Local {
					case "clef", "staff-details", "transpose":
						idx = j
					}
					if idx == j {
						break
					}
				}
				stv := &xmlNode{XMLName: xml.Name{Local: "staves"}, Content: "2"}
				at.Nodes = append(kids[:idx], append([]*xmlNode{stv}, kids[idx:]...)...)
			}
			for _, c := range at.findAll("clef") {
				c.Attrs = setAttr(c.Attrs, "number", "1")
			}
		}
		if bt != nil {
			for _, c := range bt.findAll("clef") {
				c.Attrs = setAttr(c.Attrs, "number", "2")
				if at == nil {
					at = &xmlNode{XMLName: xml.Name{Local: "attributes"}}
					ma[i].Nodes = append([]*xmlNode{at}, ma[i].Nodes...)
				}
				at.Nodes = append(at.Nodes, c)
			}
		}
		for _, c := range ma[i].Nodes {
			switch c.XMLName.Local {
			case "note", "direction":
				c.putStaff(1)
			}
		}
		bk := &xmlNode{XMLName: xml.Name{Local: "backup"},
			Nodes: []*xmlNode{{XMLName: xml.Name{Local: "duration"}, Content: fmt.Sprint(measureLength(ma[i]))}}}
		var tail []*xmlNode
		for _, c := range ma[i].Nodes {
			if c.XMLName.Local == "barline" && attrVal(c.Attrs, "location", "right") == "right" {
				tail = append(tail, c)
			}
		}
		for _, c := range tail {
			ma[i].remove(c)
		}
		ma[i].Nodes = append(ma[i].Nodes, bk)
		for _, c := range mb[i].Nodes {
			switch c.XMLName.Local {
			case "note":
				if v := c.find("voice"); v != nil {
					iv := 0
					fmt.Sscanf(v.Content, "%d", &iv)
					v.Content = fmt.Sprint(iv + 4)
				}
				for _, sl := range c.findAll("slur") {
					n := 1
					fmt.Sscanf(attrVal(sl.Attrs, "number", "1"), "%d", &n)
					sl.Attrs = setAttr(sl.Attrs, "number", fmt.Sprint(n+2))
				}
				c.putStaff(2)
				ma[i].Nodes = append(ma[i].Nodes, c)
			case "direction":
				c.putStaff(2)
				ma[i].Nodes = append(ma[i].Nodes, c)
			case "backup":
				ma[i].Nodes = append(ma[i].Nodes, c)
			}
		}
		ma[i].Nodes = append(ma[i].Nodes, tail...)
		ma[i].render(&out)
	}
	return out.String()
}

func attrVal(attrs []xml.Attr, name, def string) string {
	for _, a := range attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return def
}

func setAttr(attrs []xml.Attr, name, val string) []xml.Attr {
	for i, a := range attrs {
		if a.Name.Local == name {
			attrs[i].Value = val
			return attrs
		}
	}
	return append(attrs, xml.Attr{Name: xml.Name{Local: name}, Value: val})
}

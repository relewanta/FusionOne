package admin

import (
	"bytes"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"net/url"
	"strings"
)

// Canonicalize the message to the same small formatting set as the browser
// preview. Neither parsing nor rendering loads remote content.
func normalizeMailingHTML(input string) (string, error) {
	nodes, err := html.ParseFragment(strings.NewReader(input), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		return "", err
	}
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	allowed := map[string]bool{"b": true, "strong": true, "i": true, "em": true, "u": true, "s": true, "del": true, "code": true, "pre": true, "a": true}
	drop := map[string]bool{"script": true, "style": true, "iframe": true, "object": true, "embed": true, "svg": true, "math": true, "form": true, "input": true, "button": true, "img": true, "video": true, "audio": true, "link": true, "base": true, "template": true}
	var appendNode func(*html.Node, *html.Node)
	appendNode = func(node, target *html.Node) {
		if node.Type == html.TextNode {
			target.AppendChild(&html.Node{Type: html.TextNode, Data: node.Data})
			return
		}
		if node.Type != html.ElementNode || drop[node.Data] {
			return
		}
		if node.Data == "br" {
			target.AppendChild(&html.Node{Type: html.TextNode, Data: "\n"})
			return
		}
		destination := target
		if allowed[node.Data] {
			clean := &html.Node{Type: html.ElementNode, Data: node.Data, DataAtom: node.DataAtom}
			if node.Data == "a" {
				for _, attr := range node.Attr {
					if attr.Key != "href" {
						continue
					}
					u, err := url.Parse(attr.Val)
					if err == nil && u.User == nil && ((u.Scheme == "https" || u.Scheme == "http" || u.Scheme == "tg") && u.Host != "" || u.Scheme == "mailto" && u.Opaque != "") {
						clean.Attr = []html.Attribute{{Key: "href", Val: u.String()}}
					}
				}
			}
			if node.Data != "a" || len(clean.Attr) > 0 {
				target.AppendChild(clean)
				destination = clean
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			appendNode(child, destination)
		}
	}
	for _, node := range nodes {
		appendNode(node, root)
	}
	var out bytes.Buffer
	for node := root.FirstChild; node != nil; node = node.NextSibling {
		if err := html.Render(&out, node); err != nil {
			return "", err
		}
	}
	return out.String(), nil
}

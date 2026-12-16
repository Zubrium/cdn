package prerender

import (
	"encoding/json"
	"io"
	"net/url"
	"reflect"
	"strings"

	"golang.org/x/net/html"
)

// validTreeDocument checks the sandbox output before it becomes an immutable artifact.
// Only the worker may introduce executable scripts and the security policy.
func validTreeDocument(document string, input renderInput) bool {
	if document == "" || input.TreeVersion != 1 || input.BootstrapScript == "" || input.ContentPolicy == "" {
		return false
	}
	assets := map[string]bool{}
	for _, file := range input.Files {
		assets[file.URL] = true
	}
	tokenizer := html.NewTokenizer(strings.NewReader(document))
	counts := map[string]int{}
	inBootstrap := false
	var bootstrap strings.Builder
	for {
		kind := tokenizer.Next()
		if kind == html.ErrorToken {
			if tokenizer.Err() != io.EOF {
				return false
			}
			break
		}
		token := tokenizer.Token()
		if kind == html.DoctypeToken {
			if !strings.EqualFold(strings.TrimSpace(token.Data), "html") {
				return false
			}
			counts["doctype"]++
			continue
		}
		if kind == html.TextToken && inBootstrap {
			bootstrap.WriteString(token.Data)
			continue
		}
		if kind == html.EndTagToken && token.Data == "script" {
			inBootstrap = false
			continue
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		tag := strings.ToLower(token.Data)
		switch tag {
		case "html", "head", "body":
			counts[tag]++
		case "iframe", "object", "embed", "base":
			return false
		}
		attrs := map[string]string{}
		for _, attr := range token.Attr {
			key := strings.ToLower(attr.Key)
			value := strings.TrimSpace(attr.Val)
			if _, duplicate := attrs[key]; duplicate || strings.HasPrefix(key, "on") || key == "srcdoc" {
				return false
			}
			attrs[key] = value
			if key == "href" || key == "src" || key == "action" || key == "formaction" || key == "xlink:href" {
				u, err := url.Parse(value)
				if err != nil {
					return false
				}
				if u.Scheme != "" {
					scheme := strings.ToLower(u.Scheme)
					if !(tag == "a" && key == "href" && (scheme == "https" || scheme == "http" || scheme == "mailto" || scheme == "tel")) {
						return false
					}
				} else if u.Host != "" || strings.HasPrefix(value, "//") {
					return false
				}
			}
		}
		if tag == "meta" && attrs["http-equiv"] != "" {
			if !strings.EqualFold(attrs["http-equiv"], "content-security-policy") || attrs["content"] != input.ContentPolicy {
				return false
			}
			counts["policy"]++
		}
		if tag == "script" {
			switch {
			case attrs["type"] == "application/json" && attrs["id"] == "website-bootstrap" && attrs["src"] == "":
				counts["bootstrap"]++
				inBootstrap = true
			case attrs["type"] == "module" && attrs["src"] == input.BootstrapScript &&
				attrs["integrity"] == input.BootstrapIntegrity:
				counts["module"]++
			default:
				return false
			}
		}
		if tag == "link" && attrs["rel"] == "stylesheet" {
			if input.StyleIntegrity[attrs["href"]] == "" || input.StyleIntegrity[attrs["href"]] != attrs["integrity"] {
				return false
			}
		}
		if tag == "link" && attrs["href"] != "" && !assets[attrs["href"]] {
			return false
		}
	}
	for _, name := range []string{"doctype", "html", "head", "body", "policy", "bootstrap", "module"} {
		if counts[name] != 1 {
			return false
		}
	}
	var actual, expected any
	encoded, err := json.Marshal(input.Bootstrap)
	if err != nil || json.Unmarshal(encoded, &expected) != nil || json.Unmarshal([]byte(bootstrap.String()), &actual) != nil {
		return false
	}
	return reflect.DeepEqual(actual, expected)
}

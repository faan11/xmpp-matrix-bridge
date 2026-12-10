// Package styling converts between XMPP message styling (XEP-0393), the
// plain-text markup XMPP clients render (*strong*, _emphasis_, ~strike~,
// `code`, ``` blocks and > quotes), and Matrix HTML.
package styling

import (
	"context"
	"fmt"
	"html"
	"strings"
	"unicode"
	"unicode/utf8"

	"maunium.net/go/mautrix/format"
)

// ToMatrixHTML renders XEP-0393 styling as Matrix HTML. styled is false when
// the text has no styling, in which case the plain body is enough.
func ToMatrixHTML(text string) (htmlText string, styled bool) {
	return blocks(strings.Split(text, "\n"))
}

// blocks renders lines as preformatted blocks, quotes and plain lines.
func blocks(lines []string) (string, bool) {
	var out strings.Builder
	styled := false
	prevPlain := false
	for i := 0; i < len(lines); {
		line := lines[i]
		switch {
		case strings.HasPrefix(line, "```"):
			// A preformatted block ends at a line that is only ``` or at the
			// end of the parent block. Text after the opening ``` is a hint.
			end := i + 1
			for end < len(lines) && strings.TrimRightFunc(lines[end], unicode.IsSpace) != "```" {
				end++
			}
			out.WriteString("<pre><code>")
			out.WriteString(html.EscapeString(strings.Join(lines[i+1:end], "\n")))
			out.WriteString("</code></pre>")
			styled, prevPlain = true, false
			i = end + 1
		case strings.HasPrefix(line, ">"):
			// A quote lasts while lines start with >; its content is styled too.
			var inner []string
			for ; i < len(lines) && strings.HasPrefix(lines[i], ">"); i++ {
				inner = append(inner, strings.TrimPrefix(lines[i][1:], " "))
			}
			innerHTML, _ := blocks(inner)
			out.WriteString("<blockquote>")
			out.WriteString(innerHTML)
			out.WriteString("</blockquote>")
			styled, prevPlain = true, false
		default:
			if prevPlain {
				out.WriteString("<br>")
			}
			spanHTML, spanStyled := spans(line)
			out.WriteString(spanHTML)
			styled = styled || spanStyled
			prevPlain = true
			i++
		}
	}
	return out.String(), styled
}

var spanTags = map[byte]string{'*': "strong", '_': "em", '~': "del", '`': "code"}

// spans renders the inline styling of one line. A span opens at the start of
// the line, after whitespace or after another opening directive, with no
// whitespace right after it; it closes at the next same directive that has
// no whitespace right before it. Spans never cross lines and can't be empty.
func spans(s string) (string, bool) {
	var out strings.Builder
	styled := false
	last := 0
	for i := 0; i < len(s); i++ {
		tag, ok := spanTags[s[i]]
		if !ok || !canOpen(s, i) {
			continue
		}
		end := closing(s, i)
		if end < 0 {
			continue
		}
		out.WriteString(html.EscapeString(s[last:i]))
		inner := s[i+1 : end]
		innerHTML := html.EscapeString(inner)
		if tag != "code" {
			// Text in preformatted spans isn't styled; elsewhere spans nest.
			innerHTML, _ = spans(inner)
		}
		fmt.Fprintf(&out, "<%s>%s</%s>", tag, innerHTML, tag)
		styled = true
		i = end
		last = end + 1
	}
	out.WriteString(html.EscapeString(s[last:]))
	return out.String(), styled
}

func canOpen(s string, i int) bool {
	next, _ := utf8.DecodeRuneInString(s[i+1:])
	if i+1 >= len(s) || unicode.IsSpace(next) {
		return false
	}
	if i == 0 {
		return true
	}
	prev, _ := utf8.DecodeLastRuneInString(s[:i])
	_, prevIsDirective := spanTags[s[i-1]]
	return unicode.IsSpace(prev) || prevIsDirective
}

func closing(s string, open int) int {
	for j := open + 2; j < len(s); j++ {
		if s[j] != s[open] {
			continue
		}
		if prev, _ := utf8.DecodeLastRuneInString(s[:j]); !unicode.IsSpace(prev) {
			return j
		}
	}
	return -1
}

// htmlParser turns Matrix HTML into XEP-0393 text. Mentions become the
// mentioned user's display name; links keep their URL in parentheses.
var htmlParser = &format.HTMLParser{
	TabsToSpaces:   4,
	Newline:        "\n",
	HorizontalLine: "\n---\n",
	PillConverter:  format.DefaultPillConverter,
	BoldConverter: func(s string, _ format.Context) string {
		return wrap("*", s)
	},
	ItalicConverter: func(s string, _ format.Context) string {
		return wrap("_", s)
	},
	StrikethroughConverter: func(s string, _ format.Context) string {
		return wrap("~", s)
	},
	MonospaceConverter: func(s string, _ format.Context) string {
		return wrap("`", s)
	},
	MonospaceBlockConverter: func(code, language string, _ format.Context) string {
		code = strings.TrimSuffix(code, "\n")
		return "```" + language + "\n" + code + "\n```"
	},
}

// wrap puts directives around s if XEP-0393 can style it: the text must not
// start or end with whitespace, or clients would show the directives as-is.
func wrap(directive, s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || strings.Contains(trimmed, "\n") {
		return s
	}
	lead := s[:strings.Index(s, trimmed)]
	trail := s[len(lead)+len(trimmed):]
	return lead + directive + trimmed + directive + trail
}

// FromMatrixHTML converts a Matrix formatted body to XEP-0393 text.
func FromMatrixHTML(ctx context.Context, formattedBody string) string {
	return htmlParser.Parse(formattedBody, format.NewContext(ctx))
}

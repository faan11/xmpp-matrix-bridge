package styling

import (
	"context"
	"testing"
)

func TestToMatrixHTML(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		styled   bool
	}{
		{"plain text", "plain text", false},
		{"a <b> & c", "a &lt;b&gt; &amp; c", false},
		{"*bold* and _it_ and ~gone~", "<strong>bold</strong> and <em>it</em> and <del>gone</del>", true},
		{"run `go *test*` now", "run <code>go *test*</code> now", true},
		{"*_both_*", "<strong><em>both</em></strong>", true},
		{"*a * b*", "<strong>a * b</strong>", true},
		// Not styling: directives inside words, before whitespace, or empty.
		{"snake_case_name and 2 * 3 * 4", "snake_case_name and 2 * 3 * 4", false},
		{"https://example.com/a_b_c", "https://example.com/a_b_c", false},
		{"** and __", "** and __", false},
		{"*not closed", "*not closed", false},
		{"*across\nlines*", "*across<br>lines*", false},
		{"line one\nline *two*", "line one<br>line <strong>two</strong>", true},
		{"a\n\nb", "a<br><br>b", false},
		{"> quoted *text*\n> more\nafter", "<blockquote>quoted <strong>text</strong><br>more</blockquote>after", true},
		{">> nested\n> outer", "<blockquote><blockquote>nested</blockquote>outer</blockquote>", true},
		{"```go\nfunc *main*() {}\n  <x>\n```\nafter", "<pre><code>func *main*() {}\n  &lt;x&gt;</code></pre>after", true},
		{"```\nnever closed", "<pre><code>never closed</code></pre>", true},
		{"è *àccènto* ü", "è <strong>àccènto</strong> ü", true},
	} {
		got, styled := ToMatrixHTML(tc.in)
		if got != tc.want || styled != tc.styled {
			t.Errorf("ToMatrixHTML(%q)\n got  %q %v\n want %q %v", tc.in, got, styled, tc.want, tc.styled)
		}
	}
}

func TestFromMatrixHTML(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"<strong>bold</strong> and <em>it</em> and <del>gone</del>", "*bold* and _it_ and ~gone~"},
		{"<b>bold</b> word", "*bold* word"},
		{"run <code>go test</code>", "run `go test`"},
		{"<pre><code class=\"language-go\">func main() {}\n</code></pre>", "```go\nfunc main() {}\n```"},
		{"<blockquote><p>quoted</p></blockquote><p>reply</p>", "> quoted\n\nreply"},
		{"<a href=\"https://example.com\">site</a>", "site (https://example.com)"},
		{"<a href=\"https://example.com\">https://example.com</a>", "https://example.com"},
		{"<a href=\"https://matrix.to/#/@bob:example.org\">Bob</a>: hi", "Bob: hi"},
		{"<ul><li>one</li><li>two</li></ul>", "* one\n* two"},
		{"line<br>break", "line\nbreak"},
	} {
		if got := FromMatrixHTML(context.Background(), tc.in); got != tc.want {
			t.Errorf("FromMatrixHTML(%q)\n got  %q\n want %q", tc.in, got, tc.want)
		}
	}
}

// TestRoundTrip checks that styling sent from Matrix comes back the same.
func TestRoundTrip(t *testing.T) {
	in := "<strong>bold</strong> <em>it</em> <code>x</code>"
	text := FromMatrixHTML(context.Background(), in)
	if got, _ := ToMatrixHTML(text); got != in {
		t.Errorf("round trip: %q -> %q -> %q", in, text, got)
	}
}

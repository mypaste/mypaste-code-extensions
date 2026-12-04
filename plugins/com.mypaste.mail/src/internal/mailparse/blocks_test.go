package mailparse

import (
	"strings"
	"testing"
)

func blockKinds(blocks []Block) []string {
	kinds := make([]string, 0, len(blocks))
	for _, block := range blocks {
		kinds = append(kinds, block.Kind)
	}
	return kinds
}

func plainText(block Block) string {
	var out strings.Builder
	for _, run := range block.Runs {
		out.WriteString(run.Text)
	}
	return out.String()
}

func TestALetterKeepsItsOwnLayout(t *testing.T) {
	blocks := htmlBlocks([]string{`<html><head><style>p{color:red}</style></head><body>
		<h2>This week</h2>
		<p>Hello <b>friend</b>, the <a href="https://example.com/a?b=1">plan</a> is ready.</p>
		<ul><li>One</li><li>Two</li></ul>
		<ol start="3"><li>Third</li></ol>
		<blockquote><p>Quoted words</p></blockquote>
		<pre>  keep
  these  spaces</pre>
		<hr>
	</body></html>`}, nil)

	if got := strings.Join(blockKinds(blocks), ","); got != "h2,p,item,item,item,p,pre,rule" {
		t.Fatalf("kinds = %s", got)
	}
	if plainText(blocks[0]) != "This week" {
		t.Errorf("heading = %q", plainText(blocks[0]))
	}
	paragraph := blocks[1]
	var bold, link *Run
	for index := range paragraph.Runs {
		if paragraph.Runs[index].Bold {
			bold = &paragraph.Runs[index]
		}
		if paragraph.Runs[index].Link != "" {
			link = &paragraph.Runs[index]
		}
	}
	if bold == nil || bold.Text != "friend" {
		t.Errorf("bold run = %+v", paragraph.Runs)
	}
	if link == nil || link.Link != "https://example.com/a?b=1" || link.Text != "plan" {
		t.Errorf("link run = %+v", paragraph.Runs)
	}
	unordered, ordered := blocks[2], blocks[4]
	if unordered.Ordered || unordered.Index != 1 || plainText(unordered) != "One" {
		t.Errorf("first item = %+v", unordered)
	}
	if !ordered.Ordered || ordered.Index != 3 || plainText(ordered) != "Third" {
		t.Errorf("ordered item = %+v", ordered)
	}
	if blocks[5].Depth != 1 || plainText(blocks[5]) != "Quoted words" {
		t.Errorf("quote = %+v", blocks[5])
	}
	if blocks[6].Text != "keep\n  these  spaces" {
		t.Errorf("pre = %q", blocks[6].Text)
	}
}

func TestTheReaderDropsWhatThePageMustNotSee(t *testing.T) {
	blocks := htmlBlocks([]string{`<p onclick="alert(1)">Safe</p>
		<script>alert("x")</script>
		<p><a href="javascript:alert(1)">bad</a> <a href="HTTPS://ok.example/">good</a></p>
		<p><img src="https://tracker.example/p.gif" alt="A chart"></p>`}, nil)
	var links []string
	for _, block := range blocks {
		for _, run := range block.Runs {
			if run.Link != "" {
				links = append(links, run.Link)
			}
		}
	}
	if len(links) != 1 || links[0] != "HTTPS://ok.example/" {
		t.Fatalf("links = %v", links)
	}
	all := ""
	for _, block := range blocks {
		all += plainText(block) + " "
	}
	if strings.Contains(all, "alert") || strings.Contains(all, "<") {
		t.Fatalf("markup leaked: %q", all)
	}
	// A remote picture is drawn from its address, and its alt text is kept on
	// the block the page names it with.
	var picture *Block
	for index := range blocks {
		if blocks[index].Kind == "image" {
			picture = &blocks[index]
		}
	}
	if picture == nil || picture.Source != "https://tracker.example/p.gif" || picture.Text != "A chart" {
		t.Fatalf("remote picture = %+v", picture)
	}
}

func TestInlineMarkupKeepsOneSpace(t *testing.T) {
	blocks := htmlBlocks([]string{`<p>Hello <b> bold </b> world &amp; <em>more</em></p>`}, nil)
	if len(blocks) != 1 {
		t.Fatalf("blocks = %+v", blocks)
	}
	if got := plainText(blocks[0]); got != "Hello bold world & more" {
		t.Fatalf("text = %q", got)
	}
}

func TestAPlainLetterBecomesParagraphsAndLinks(t *testing.T) {
	blocks := textBlocks("First line\nsecond line\n\nVisit https://example.com/x, thanks.\n\n> a quote\n> more")
	if got := strings.Join(blockKinds(blocks), ","); got != "p,p,p" {
		t.Fatalf("kinds = %s", got)
	}
	if plainText(blocks[0]) != "First line\nsecond line" {
		t.Errorf("paragraph = %q", plainText(blocks[0]))
	}
	if blocks[1].Runs[1].Link != "https://example.com/x" {
		t.Errorf("link run = %+v", blocks[1].Runs)
	}
	if blocks[2].Depth != 1 || plainText(blocks[2]) != "a quote\nmore" {
		t.Errorf("quote = %+v", blocks[2])
	}
}

func TestTheLayoutStopsAtItsCap(t *testing.T) {
	var source strings.Builder
	source.WriteString("<body>")
	for index := 0; index < MaxBlocks*2; index++ {
		source.WriteString("<p>line</p>")
	}
	source.WriteString("</body>")
	blocks := htmlBlocks([]string{source.String()}, nil)
	if len(blocks) != MaxBlocks {
		t.Fatalf("blocks = %d", len(blocks))
	}
}

func TestExtractCarriesBlocksForAnHTMLMessage(t *testing.T) {
	body := `--b
Content-Type: text/plain; charset="UTF-8"

plain version
--b
Content-Type: text/html; charset="UTF-8"

<p>rich <b>version</b></p>
--b--`
	extracted := Extract(`multipart/alternative; boundary="b"`, "", []byte("\r\n"+strings.ReplaceAll(body, "\n", "\r\n")))
	if len(extracted.Blocks) != 1 || extracted.Blocks[0].Kind != "p" {
		t.Fatalf("blocks = %+v", extracted.Blocks)
	}
	if plainText(extracted.Blocks[0]) != "rich version" {
		t.Errorf("block text = %q", plainText(extracted.Blocks[0]))
	}
	if !strings.Contains(extracted.Text, "plain version") {
		t.Errorf("flattened text = %q", extracted.Text)
	}
}

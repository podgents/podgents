package run

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// maxFallbackReplyRunes bounds the tool output that is published as a topic message when the run
// did not post one itself. A real closing message is a few thousand words at most; anything larger
// is usually the raw stream (every text delta plus a line per tool call), whose head is process
// narration rather than the answer. Such a body is not published even partially: keeping a prefix
// would expose the narration and still drop the conclusion.
const maxFallbackReplyRunes = 8000

// fallbackReplyBody returns the text to publish for a run that did not post its own message,
// replacing an oversized body with a notice that says so and points at the run output.
func fallbackReplyBody(body string) string {
	trimmed := strings.TrimSpace(body)
	if utf8.RuneCountInString(trimmed) <= maxFallbackReplyRunes {
		return body
	}
	return fmt.Sprintf("这次运行的最终输出有 %d 个字符，可能是过程日志而不是结论，因此没有原样发布；完整内容见这次运行的输出日志。",
		utf8.RuneCountInString(trimmed))
}

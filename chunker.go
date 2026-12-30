package main

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ChunkPolicy controls long-document segmentation, concurrency, timeout, retry and budget limits.
type ChunkPolicy struct {
	SinglePassMaxRunes int
	TargetChunkRunes   int
	MaxChunkRunes      int
	OverlapRunes       int
	MaxChunks          int
	MaxTotalCalls      int
	MaxConcurrency     int
	ReduceBatchSize    int
	ReduceMaxRunes     int
	ChunkTimeout       time.Duration
	TotalTimeout       time.Duration
	MaxCallRetries     int
	RetryBaseDelay     time.Duration
}

func defaultChunkPolicy() ChunkPolicy {
	return ChunkPolicy{
		SinglePassMaxRunes: 12000,
		TargetChunkRunes:   7000,
		MaxChunkRunes:      8000,
		OverlapRunes:       240,
		MaxChunks:          24,
		MaxTotalCalls:      32,
		MaxConcurrency:     2,
		ReduceBatchSize:    8,
		ReduceMaxRunes:     10000,
		ChunkTimeout:       90 * time.Second,
		TotalTimeout:       8 * time.Minute,
		MaxCallRetries:     2,
		RetryBaseDelay:     600 * time.Millisecond,
	}
}

func (p ChunkPolicy) normalized() ChunkPolicy {
	d := defaultChunkPolicy()
	if p.SinglePassMaxRunes <= 0 {
		p.SinglePassMaxRunes = d.SinglePassMaxRunes
	}
	if p.TargetChunkRunes <= 0 {
		p.TargetChunkRunes = d.TargetChunkRunes
	}
	if p.MaxChunkRunes < p.TargetChunkRunes {
		p.MaxChunkRunes = max(p.TargetChunkRunes, d.MaxChunkRunes)
		if p.TargetChunkRunes < d.TargetChunkRunes {
			p.MaxChunkRunes = p.TargetChunkRunes + max(100, p.TargetChunkRunes/5)
		}
	}
	if p.OverlapRunes < 0 {
		p.OverlapRunes = 0
	}
	if p.OverlapRunes > p.TargetChunkRunes/3 {
		p.OverlapRunes = p.TargetChunkRunes / 3
	}
	if p.MaxChunks <= 0 {
		p.MaxChunks = d.MaxChunks
	}
	if p.MaxTotalCalls <= 0 {
		p.MaxTotalCalls = d.MaxTotalCalls
	}
	if p.MaxConcurrency <= 0 {
		p.MaxConcurrency = d.MaxConcurrency
	}
	if p.ReduceBatchSize < 2 {
		p.ReduceBatchSize = d.ReduceBatchSize
	}
	if p.ReduceMaxRunes <= 0 {
		p.ReduceMaxRunes = d.ReduceMaxRunes
	}
	if p.ChunkTimeout <= 0 {
		p.ChunkTimeout = d.ChunkTimeout
	}
	if p.TotalTimeout <= 0 {
		p.TotalTimeout = d.TotalTimeout
	}
	if p.MaxCallRetries < 0 {
		p.MaxCallRetries = 0
	}
	if p.RetryBaseDelay <= 0 {
		p.RetryBaseDelay = d.RetryBaseDelay
	}
	return p
}

// TextChunk represents one ordered, Unicode-safe slice of a long document with boundary metadata.
type TextChunk struct {
	Index       int
	Total       int
	StartRune   int
	EndRune     int
	RuneCount   int
	Heading     string
	PrevContext string
	Content     string
	HasCode     bool
}

type textUnit struct {
	text      string
	startRune int
	endRune   int
	runes     int
	isCode    bool
	isHeading bool
	fenceOpen string
}

func normalizeBodyForChunking(body string) string {
	s := strings.ReplaceAll(body, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimSpace(s)
}

func isFenceLine(trimmed string) (string, bool) {
	if strings.HasPrefix(trimmed, "```") {
		return "```", true
	}
	if strings.HasPrefix(trimmed, "~~~") {
		return "~~~", true
	}
	return "", false
}

func isIndentedCodeLine(raw string) bool {
	return strings.HasPrefix(raw, "\t") || strings.HasPrefix(raw, "    ")
}

func isGoDeclOrSignatureLine(trimmed string) bool {
	for _, pfx := range []string{"package ", "func ", "type ", "var ", "const ", "import "} {
		if strings.HasPrefix(trimmed, pfx) {
			return true
		}
	}
	return false
}

func looksLikeHeading(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "#") {
		return utf8.RuneCountInString(trimmed) <= 120
	}
	rc := utf8.RuneCountInString(trimmed)
	if rc < 2 || rc > 72 {
		return false
	}
	if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "-") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "$") {
		return false
	}
	last, _ := utf8.DecodeLastRuneInString(trimmed)
	switch last {
	case '.', '。', '!', '！', '?', '？', ';', '；', ',', '，', ':', '：', '{', '}', ')', ']', '`':
		return false
	}
	return !strings.Contains(trimmed, "://")
}

// parseTextUnits segments normalized text into semantic units (paragraphs, headings, code blocks)
// while tracking exact Unicode rune offsets in the normalized document.
func parseTextUnits(norm string) []textUnit {
	if norm == "" {
		return nil
	}
	rawLines := strings.Split(norm, "\n")
	hasBlankLines := false
	for _, l := range rawLines {
		if strings.TrimSpace(l) == "" {
			hasBlankLines = true
			break
		}
	}

	type lineSpan struct {
		raw       string
		startRune int
		endRune   int
	}
	spans := make([]lineSpan, len(rawLines))
	cursor := 0
	for i, l := range rawLines {
		rc := utf8.RuneCountInString(l)
		spans[i] = lineSpan{raw: l, startRune: cursor, endRune: cursor + rc}
		cursor += rc + 1 // +1 for '\n'
	}

	var units []textUnit
	flushParagraph := func(buf []lineSpan) {
		if len(buf) == 0 {
			return
		}
		var sb strings.Builder
		for idx, sp := range buf {
			if idx > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(sp.raw)
		}
		txt := sb.String()
		isHead := len(buf) == 1 && looksLikeHeading(txt)
		units = append(units, textUnit{
			text:      txt,
			startRune: buf[0].startRune,
			endRune:   buf[len(buf)-1].endRune,
			runes:     utf8.RuneCountInString(txt),
			isHeading: isHead,
		})
	}

	var para []lineSpan
	for i := 0; i < len(spans); {
		sp := spans[i]
		trimmed := strings.TrimSpace(sp.raw)

		// 1. Blank line terminates paragraph.
		if trimmed == "" {
			flushParagraph(para)
			para = para[:0]
			i++
			continue
		}

		// 2. Fenced code block (``` or ~~~).
		if fence, ok := isFenceLine(trimmed); ok {
			flushParagraph(para)
			para = para[:0]
			start := i
			i++
			for i < len(spans) {
				if strings.HasPrefix(strings.TrimSpace(spans[i].raw), fence) {
					i++
					break
				}
				i++
			}
			var sb strings.Builder
			for k := start; k < i; k++ {
				if k > start {
					sb.WriteByte('\n')
				}
				sb.WriteString(spans[k].raw)
			}
			txt := sb.String()
			units = append(units, textUnit{
				text:      txt,
				startRune: spans[start].startRune,
				endRune:   spans[i-1].endRune,
				runes:     utf8.RuneCountInString(txt),
				isCode:    true,
				fenceOpen: trimmed,
			})
			continue
		}

		// 3. Multi-line C/Go block comment /* ... */.
		if strings.HasPrefix(trimmed, "/*") && !strings.Contains(trimmed[2:], "*/") {
			flushParagraph(para)
			para = para[:0]
			start := i
			i++
			for i < len(spans) {
				if strings.Contains(spans[i].raw, "*/") {
					i++
					break
				}
				i++
			}
			var sb strings.Builder
			for k := start; k < i; k++ {
				if k > start {
					sb.WriteByte('\n')
				}
				sb.WriteString(spans[k].raw)
			}
			txt := sb.String()
			units = append(units, textUnit{
				text:      txt,
				startRune: spans[start].startRune,
				endRune:   spans[i-1].endRune,
				runes:     utf8.RuneCountInString(txt),
				isCode:    true,
			})
			continue
		}

		// 4. Indented code block (tabs or >=4 leading spaces).
		if isIndentedCodeLine(sp.raw) {
			flushParagraph(para)
			para = para[:0]
			start := i
			i++
			for i < len(spans) && (isIndentedCodeLine(spans[i].raw) || (strings.TrimSpace(spans[i].raw) == "" && i+1 < len(spans) && isIndentedCodeLine(spans[i+1].raw))) {
				i++
			}
			var sb strings.Builder
			for k := start; k < i; k++ {
				if k > start {
					sb.WriteByte('\n')
				}
				sb.WriteString(spans[k].raw)
			}
			txt := sb.String()
			units = append(units, textUnit{
				text:      txt,
				startRune: spans[start].startRune,
				endRune:   spans[i-1].endRune,
				runes:     utf8.RuneCountInString(txt),
				isCode:    true,
			})
			continue
		}

		// 5. Consecutive // code-comment block (common in extracted technical docs like go.dev).
		if strings.HasPrefix(trimmed, "//") && i+1 < len(spans) && strings.HasPrefix(strings.TrimSpace(spans[i+1].raw), "//") {
			flushParagraph(para)
			para = para[:0]
			start := i
			i++
			for i < len(spans) && strings.HasPrefix(strings.TrimSpace(spans[i].raw), "//") {
				i++
			}
			if i < len(spans) && isGoDeclOrSignatureLine(strings.TrimSpace(spans[i].raw)) {
				i++
			}
			var sb strings.Builder
			for k := start; k < i; k++ {
				if k > start {
					sb.WriteByte('\n')
				}
				sb.WriteString(spans[k].raw)
			}
			txt := sb.String()
			units = append(units, textUnit{
				text:      txt,
				startRune: spans[start].startRune,
				endRune:   spans[i-1].endRune,
				runes:     utf8.RuneCountInString(txt),
				isCode:    true,
			})
			continue
		}

		// 6. Regular prose / heading line.
		if !hasBlankLines {
			// When extracted text has single-newline paragraphs (e.g. fetch.go normalizeExtractedText),
			// each line is already a distinct paragraph or heading.
			flushParagraph([]lineSpan{sp})
			i++
			continue
		}

		if looksLikeHeading(sp.raw) && len(para) == 0 {
			flushParagraph([]lineSpan{sp})
			i++
			continue
		}

		para = append(para, sp)
		i++
	}
	flushParagraph(para)
	return units
}

// splitOversizedUnit breaks a single unit exceeding maxRunes safely by lines (for code),
// sentences, clauses, or Unicode rune boundaries (never splitting UTF-8 or combining marks).
func splitOversizedUnit(u textUnit, targetRunes, maxRunes int) []textUnit {
	if u.runes <= maxRunes {
		return []textUnit{u}
	}
	if u.isCode {
		return splitOversizedCodeUnit(u, targetRunes, maxRunes)
	}
	return splitOversizedProseUnit(u, targetRunes, maxRunes)
}

func splitOversizedCodeUnit(u textUnit, targetRunes, maxRunes int) []textUnit {
	lines := strings.Split(u.text, "\n")
	var openFence, closeFence string
	bodyLines := lines
	offsetRune := u.startRune
	if u.fenceOpen != "" && len(lines) >= 2 {
		if fenceMark, ok := isFenceLine(strings.TrimSpace(lines[0])); ok {
			openFence = lines[0]
			closeFence = fenceMark
			offsetRune += utf8.RuneCountInString(lines[0]) + 1
			endIdx := len(lines)
			if strings.HasPrefix(strings.TrimSpace(lines[len(lines)-1]), fenceMark) {
				endIdx--
			}
			bodyLines = lines[1:endIdx]
		}
	}
	fenceOverhead := 0
	if openFence != "" {
		fenceOverhead = utf8.RuneCountInString(openFence) + utf8.RuneCountInString(closeFence) + 2
	}
	innerTarget := max(128, targetRunes-fenceOverhead)
	innerMax := max(innerTarget, maxRunes-fenceOverhead)

	var out []textUnit
	var cur []string
	curRunes := 0
	partStart := offsetRune
	cursor := offsetRune

	flush := func(endPos int) {
		if len(cur) == 0 {
			return
		}
		txt := strings.Join(cur, "\n")
		if openFence != "" {
			txt = openFence + "\n" + txt + "\n" + closeFence
		}
		out = append(out, textUnit{
			text:      txt,
			startRune: partStart,
			endRune:   endPos,
			runes:     utf8.RuneCountInString(txt),
			isCode:    true,
			fenceOpen: openFence,
		})
		cur = cur[:0]
		curRunes = 0
	}

	for _, line := range bodyLines {
		rc := utf8.RuneCountInString(line)
		lineEnd := cursor + rc
		if rc > innerMax {
			flush(cursor)
			for _, piece := range splitRunesSafe(line, cursor, innerTarget, innerMax) {
				txt := piece.text
				if openFence != "" {
					txt = openFence + "\n" + txt + "\n" + closeFence
				}
				out = append(out, textUnit{
					text:      txt,
					startRune: piece.startRune,
					endRune:   piece.endRune,
					runes:     utf8.RuneCountInString(txt),
					isCode:    true,
					fenceOpen: openFence,
				})
			}
			cursor = lineEnd + 1
			partStart = cursor
			continue
		}
		sep := 0
		if len(cur) > 0 {
			sep = 1
		}
		if len(cur) > 0 && curRunes+sep+rc > innerMax {
			flush(cursor - 1)
			partStart = cursor
		}
		if len(cur) == 0 {
			partStart = cursor
		}
		cur = append(cur, line)
		curRunes += sep + rc
		cursor = lineEnd + 1
	}
	flush(u.endRune)
	return out
}

func isSentenceCloseFollower(r rune) bool {
	switch r {
	case '"', '\'', '”', '’', '」', '』', ')', '）', ']', '】', '》':
		return true
	}
	return false
}

// splitSentencesWithOffsets splits prose into sentences preserving exact rune ranges.
func splitSentencesWithOffsets(s string, baseOffset int) []textUnit {
	runes := []rune(s)
	n := len(runes)
	if n == 0 {
		return nil
	}
	var out []textUnit
	segStart := 0
	for i := 0; i < n; i++ {
		r := runes[i]
		isBreak := false
		switch r {
		case '。', '！', '？', '；', '\n':
			isBreak = true
		case '.', '!', '?', ';':
			// Avoid splitting decimals or hostnames like 1.19 or go.dev.
			nextIsSpaceOrEnd := i+1 == n || unicode.IsSpace(runes[i+1]) || isSentenceCloseFollower(runes[i+1])
			prevIsDigit := i > 0 && unicode.IsDigit(runes[i-1])
			nextIsDigit := i+1 < n && unicode.IsDigit(runes[i+1])
			if nextIsSpaceOrEnd && !(r == '.' && prevIsDigit && nextIsDigit) {
				isBreak = true
			}
		}
		if isBreak {
			end := i + 1
			for end < n && isSentenceCloseFollower(runes[end]) {
				end++
			}
			for end < n && (runes[end] == ' ' || runes[end] == '\t') {
				end++
			}
			piece := strings.TrimSpace(string(runes[segStart:end]))
			if piece != "" {
				out = append(out, textUnit{
					text:      piece,
					startRune: baseOffset + segStart,
					endRune:   baseOffset + end,
					runes:     utf8.RuneCountInString(piece),
				})
			}
			segStart = end
			i = end - 1
		}
	}
	if segStart < n {
		piece := strings.TrimSpace(string(runes[segStart:]))
		if piece != "" {
			out = append(out, textUnit{
				text:      piece,
				startRune: baseOffset + segStart,
				endRune:   baseOffset + n,
				runes:     utf8.RuneCountInString(piece),
			})
		}
	}
	return out
}

func splitOversizedProseUnit(u textUnit, targetRunes, maxRunes int) []textUnit {
	sentences := splitSentencesWithOffsets(u.text, u.startRune)
	if len(sentences) == 0 {
		return splitRunesSafe(u.text, u.startRune, targetRunes, maxRunes)
	}
	var out []textUnit
	var sb strings.Builder
	curRunes := 0
	partStart := 0
	partEnd := 0

	flush := func() {
		if sb.Len() == 0 {
			return
		}
		txt := strings.TrimSpace(sb.String())
		if txt != "" {
			out = append(out, textUnit{
				text:      txt,
				startRune: partStart,
				endRune:   partEnd,
				runes:     utf8.RuneCountInString(txt),
			})
		}
		sb.Reset()
		curRunes = 0
	}

	for _, sent := range sentences {
		if sent.runes > maxRunes {
			flush()
			out = append(out, splitRunesSafe(sent.text, sent.startRune, targetRunes, maxRunes)...)
			continue
		}
		sep := ""
		sepRunes := 0
		if sb.Len() > 0 {
			sep = " "
			sepRunes = 1
		}
		if sb.Len() > 0 && curRunes+sepRunes+sent.runes > maxRunes {
			flush()
			sep = ""
			sepRunes = 0
		}
		if sb.Len() == 0 {
			partStart = sent.startRune
		}
		sb.WriteString(sep)
		sb.WriteString(sent.text)
		curRunes += sepRunes + sent.runes
		partEnd = sent.endRune
		if curRunes >= targetRunes {
			flush()
		}
	}
	flush()
	return out
}

func isCombiningOrJoiner(r rune) bool {
	return unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || unicode.Is(unicode.Me, r) || r == '\u200d' || r == '\ufe0f'
}

// splitRunesSafe splits an unpunctuated or ultra-long segment on clause punctuation, whitespace,
// or safe Unicode rune boundaries (never splitting combining marks / ZWJ sequences).
func splitRunesSafe(s string, baseOffset, targetRunes, maxRunes int) []textUnit {
	runes := []rune(s)
	n := len(runes)
	if n == 0 {
		return nil
	}
	if targetRunes < 32 {
		targetRunes = 32
	}
	if maxRunes < targetRunes {
		maxRunes = targetRunes
	}
	var out []textUnit
	for start := 0; start < n; {
		if n-start <= maxRunes {
			piece := strings.TrimSpace(string(runes[start:]))
			if piece != "" {
				out = append(out, textUnit{
					text:      piece,
					startRune: baseOffset + start,
					endRune:   baseOffset + n,
					runes:     utf8.RuneCountInString(piece),
				})
			}
			break
		}
		limit := min(start+maxRunes, n)
		prefer := min(start+targetRunes, limit)
		cut := -1
		minSearch := start + max(1, targetRunes/2)
		// Prefer clause boundary or whitespace near targetRunes.
		for j := limit - 1; j >= minSearch; j-- {
			r := runes[j]
			if r == '，' || r == ',' || r == '、' || r == '：' || r == ':' || unicode.IsSpace(r) {
				cut = j + 1
				break
			}
		}
		if cut == -1 {
			cut = prefer
			// Avoid cutting right before a combining mark or ZWJ.
			for cut < limit && isCombiningOrJoiner(runes[cut]) {
				cut++
			}
			if cut == limit && cut > start+1 {
				for cut > start+1 && isCombiningOrJoiner(runes[cut-1]) {
					cut--
				}
			}
		}
		if cut <= start {
			cut = min(start+maxRunes, n)
		}
		piece := strings.TrimSpace(string(runes[start:cut]))
		if piece != "" {
			out = append(out, textUnit{
				text:      piece,
				startRune: baseOffset + start,
				endRune:   baseOffset + cut,
				runes:     utf8.RuneCountInString(piece),
			})
		}
		start = cut
		for start < n && unicode.IsSpace(runes[start]) {
			start++
		}
	}
	return out
}

func tailContext(content string, maxRunes int) string {
	if maxRunes <= 0 || content == "" {
		return ""
	}
	runes := []rune(strings.TrimSpace(content))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	tail := runes[len(runes)-maxRunes:]
	// Try to align the start of overlap to a clean newline or sentence/space boundary.
	for i := 0; i < len(tail)/2; i++ {
		r := tail[i]
		if r == '\n' || r == '。' || r == '！' || r == '？' || r == '.' {
			if i+1 < len(tail) {
				trimmed := strings.TrimSpace(string(tail[i+1:]))
				if utf8.RuneCountInString(trimmed) >= maxRunes/3 {
					return trimmed
				}
			}
		}
	}
	for i := 0; i < len(tail)/3; i++ {
		if unicode.IsSpace(tail[i]) {
			trimmed := strings.TrimSpace(string(tail[i+1:]))
			if trimmed != "" {
				return trimmed
			}
		}
	}
	// Avoid starting on a combining mark.
	start := 0
	for start < len(tail)-1 && isCombiningOrJoiner(tail[start]) {
		start++
	}
	return strings.TrimSpace(string(tail[start:]))
}

// chunkDocument splits normalized document text into ordered, Unicode-safe chunks covering
// the entire document from rune 0 to totalRunes with boundary context and heading hints.
func chunkDocument(body string, policy ChunkPolicy) ([]TextChunk, int) {
	policy = policy.normalized()
	norm := normalizeBodyForChunking(body)
	totalRunes := utf8.RuneCountInString(norm)
	if totalRunes == 0 {
		return nil, 0
	}
	if totalRunes <= policy.SinglePassMaxRunes {
		return []TextChunk{{
			Index:     1,
			Total:     1,
			StartRune: 0,
			EndRune:   totalRunes,
			RuneCount: totalRunes,
			Content:   norm,
		}}, totalRunes
	}

	rawUnits := parseTextUnits(norm)
	units := make([]textUnit, 0, len(rawUnits))
	for _, u := range rawUnits {
		if u.runes > policy.MaxChunkRunes {
			units = append(units, splitOversizedUnit(u, policy.TargetChunkRunes, policy.MaxChunkRunes)...)
		} else {
			units = append(units, u)
		}
	}

	var chunks []TextChunk
	var curUnits []textUnit
	curRunes := 0
	curHasCode := false
	lastHeading := ""
	chunkHeading := ""

	flushChunk := func() {
		if len(curUnits) == 0 {
			return
		}
		var sb strings.Builder
		for i, u := range curUnits {
			if i > 0 {
				sb.WriteString("\n\n")
			}
			sb.WriteString(u.text)
		}
		content := sb.String()
		chunks = append(chunks, TextChunk{
			StartRune: curUnits[0].startRune,
			EndRune:   curUnits[len(curUnits)-1].endRune,
			RuneCount: utf8.RuneCountInString(content),
			Heading:   chunkHeading,
			Content:   content,
			HasCode:   curHasCode,
		})
		curUnits = curUnits[:0]
		curRunes = 0
		curHasCode = false
		chunkHeading = lastHeading
	}

	for _, u := range units {
		sep := 0
		if len(curUnits) > 0 {
			sep = 2 // "\n\n"
		}
		// Prefer starting a new chunk cleanly on a heading once we are reasonably close to target size.
		if u.isHeading && len(curUnits) > 0 && curRunes >= (policy.TargetChunkRunes*65)/100 {
			flushChunk()
			sep = 0
		}
		if len(curUnits) > 0 && curRunes+sep+u.runes > policy.MaxChunkRunes {
			flushChunk()
			sep = 0
		}
		if len(curUnits) == 0 {
			if u.isHeading {
				chunkHeading = strings.TrimSpace(u.text)
			} else {
				chunkHeading = lastHeading
			}
		}
		if u.isHeading {
			lastHeading = strings.TrimSpace(u.text)
		}
		curUnits = append(curUnits, u)
		curRunes += sep + u.runes
		if u.isCode {
			curHasCode = true
		}
		// Once we reach target size on a clean non-heading boundary, flush so chunks stay balanced.
		if !u.isHeading && curRunes >= policy.TargetChunkRunes {
			flushChunk()
		}
	}
	flushChunk()

	total := len(chunks)
	for i := range chunks {
		chunks[i].Index = i + 1
		chunks[i].Total = total
		if i > 0 {
			chunks[i].PrevContext = tailContext(chunks[i-1].Content, policy.OverlapRunes)
		}
	}
	return chunks, totalRunes
}

// estimateReduceCalls calculates how many reduce calls are needed (including hierarchical reduce levels).
func estimateReduceCalls(chunkCount, batchSize int) (calls int, levels int) {
	if chunkCount <= 1 {
		return 0, 0
	}
	if batchSize < 2 {
		batchSize = 8
	}
	cur := chunkCount
	for cur > 1 {
		levels++
		if cur <= batchSize {
			calls++
			break
		}
		groups := (cur + batchSize - 1) / batchSize
		calls += groups
		cur = groups
	}
	return calls, levels
}

func estimateAnalysisProgress(body, provider string, policy ChunkPolicy) AnalysisProgress {
	policy = policy.normalized()
	norm := normalizeBodyForChunking(body)
	totalRunes := utf8.RuneCountInString(norm)
	if totalRunes == 0 {
		return AnalysisProgress{}
	}
	if provider == "demo" || provider == "offline" || provider == "" {
		return AnalysisProgress{
			Mode:           provider,
			BodyRunes:      totalRunes,
			TotalChunks:    1,
			EstimatedCalls: 0,
		}
	}
	if totalRunes <= policy.SinglePassMaxRunes {
		return AnalysisProgress{
			Mode:           "single",
			BodyRunes:      totalRunes,
			TotalChunks:    1,
			EstimatedCalls: 1,
		}
	}
	chunks, _ := chunkDocument(norm, policy)
	n := len(chunks)
	reduceCalls, levels := estimateReduceCalls(n, policy.ReduceBatchSize)
	estCalls := n + reduceCalls
	overLimit := n > policy.MaxChunks || estCalls > policy.MaxTotalCalls
	msg := fmt.Sprintf("长文预计分 %d 段提取并汇总（约 %d 次模型调用）", n, estCalls)
	if overLimit {
		msg = fmt.Sprintf("正文需分 %d 段（超过单篇上限 %d 段），分析前需精简或拆分", n, policy.MaxChunks)
	}
	return AnalysisProgress{
		Mode:           "chunked",
		BodyRunes:      totalRunes,
		TotalChunks:    n,
		ReduceLevels:   levels,
		EstimatedCalls: estCalls,
		OverLimit:      overLimit,
		Message:        msg,
	}
}

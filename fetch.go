package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	readability "codeberg.org/readeck/go-readability/v2"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

var (
	errFetchURL      = errors.New("无效的公开 HTTP(S) 网址（仅支持标准 80/443 端口且不含凭据）")
	errFetchBlocked  = errors.New("目标解析为非公网或受限地址，已按安全策略拦截")
	errFetchRedirect = errors.New("网页重定向次数过多或跳转至不受支持的地址")
	errFetchBusy     = errors.New("当前并发抓取任务较多，请稍后重试")
	errFetchNetwork  = errors.New("直连目标网页超时或网络不可达（安全抓取不走系统代理，部分纯 IPv4 站点可能无法直连）")
	errFetchStatus   = errors.New("目标网页返回非 200 状态或不支持的内容类型")
	errFetchTooLarge = errors.New("目标网页体积超过 4 MiB 上限")
	errFetchReadable = errors.New("未能从网页提取有效正文（可能为空白页或纯客户端渲染）")
)

func fetchErrorMessage(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errFetchBusy):
		return errFetchBusy.Error()
	case errors.Is(err, errFetchBlocked):
		return errFetchBlocked.Error()
	case errors.Is(err, errFetchRedirect):
		return errFetchRedirect.Error()
	case errors.Is(err, errFetchURL):
		return errFetchURL.Error()
	case errors.Is(err, errFetchStatus):
		return errFetchStatus.Error()
	case errors.Is(err, errFetchTooLarge):
		return errFetchTooLarge.Error()
	case errors.Is(err, errFetchReadable):
		return errFetchReadable.Error()
	case errors.Is(err, errFetchNetwork), errors.Is(err, context.DeadlineExceeded):
		return errFetchNetwork.Error()
	default:
		var ne net.Error
		if errors.As(err, &ne) {
			return errFetchNetwork.Error()
		}
		return "无法提取公开网页，请检查网址、网络及正文"
	}
}

var blocked = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func webURL(u *url.URL) bool {
	if u == nil || u.User != nil || u.Hostname() == "" || len(u.String()) > 4096 || strings.ContainsAny(u.Host, "%\\") {
		return false
	}
	return u.Scheme == "http" && (u.Port() == "" || u.Port() == "80") || u.Scheme == "https" && (u.Port() == "" || u.Port() == "443")
}

var trackingQueryParams = map[string]bool{
	"fbclid": true, "gclid": true, "dclid": true, "msclkid": true,
	"twclid": true, "yclid": true, "mc_cid": true, "mc_eid": true,
	"igshid": true, "_hsenc": true, "_hsmi": true, "mkt_tok": true,
	"spm": true, "vd_source": true,
}

func isTrackingParam(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	return strings.HasPrefix(k, "utm_") || trackingQueryParams[k]
}

func hasDisallowedControl(s string, allowWhitespace bool) bool {
	for _, r := range s {
		if r == 0 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return true
		}
		if r < 0x20 {
			if allowWhitespace && (r == '\n' || r == '\r' || r == '\t') {
				continue
			}
			return true
		}
	}
	return false
}

func validateManualBody(raw string) (string, error) {
	if len(raw) > 1<<20 || !utf8.ValidString(raw) || hasDisallowedControl(raw, true) {
		return "", errors.New("正文包含非法控制字符或超过 1 MiB 上限")
	}
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimSpace(s), nil
}

func normalizeURLObject(u *url.URL) string {
	clone := *u
	clone.Scheme = strings.ToLower(clone.Scheme)
	host := strings.TrimSuffix(strings.ToLower(clone.Hostname()), ".")
	port := clone.Port()
	if (clone.Scheme == "http" && port == "80") || (clone.Scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		clone.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		clone.Host = "[" + host + "]"
	} else {
		clone.Host = host
	}
	clone.Fragment = ""
	clone.RawFragment = ""
	if clone.RawQuery != "" {
		q := clone.Query()
		for k := range q {
			if isTrackingParam(k) {
				q.Del(k)
			}
		}
		clone.RawQuery = q.Encode()
	}
	if clone.Path == "" || clone.Path == "/" {
		clone.Path = "/"
		clone.RawPath = ""
	} else {
		trimmed := strings.TrimRight(clone.Path, "/")
		if trimmed == "" {
			clone.Path = "/"
		} else {
			clone.Path = trimmed
		}
		clone.RawPath = ""
	}
	return clone.String()
}

// normalizeBookmarkURL validates and canonicalizes a public HTTP(S) bookmark URL.
func normalizeBookmarkURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 4096 || strings.Contains(s, "\\") || hasDisallowedControl(s, false) {
		return "", errFetchURL
	}
	u, err := url.Parse(s)
	if err != nil || !webURL(u) {
		return "", errFetchURL
	}
	return normalizeURLObject(u), nil
}

// canonicalizeURL normalizes any HTTP(S) URL for deduplication (including synced items with custom ports).
func canonicalizeURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if norm, err := normalizeBookmarkURL(s); err == nil {
		return norm
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
		return s
	}
	return normalizeURLObject(u)
}

// validatePublicURL verifies protocol, port, credentials, and blocks private/loopback hosts for manual saves.
func validatePublicURL(ctx context.Context, raw string) (string, error) {
	norm, err := normalizeBookmarkURL(raw)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(norm)
	if err != nil {
		return "", errFetchURL
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return "", errFetchURL
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return "", errFetchBlocked
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !public(ip) {
			return "", errFetchBlocked
		}
		return norm, nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if ips, err := net.DefaultResolver.LookupNetIP(lookupCtx, "ip", host); err == nil && len(ips) > 0 {
		for _, ip := range ips {
			if !public(ip) {
				return "", errFetchBlocked
			}
		}
	}
	return norm, nil
}

// interleaveIPs deduplicates and alternates IPv6 and IPv4 addresses (RFC 8305 style)
// so unreachable addresses of one family cannot starve the other family within the timeout.
func interleaveIPs(ips []netip.Addr) []netip.Addr {
	seen := make(map[netip.Addr]bool, len(ips))
	var v6, v4 []netip.Addr
	for _, ip := range ips {
		ip = ip.Unmap()
		if seen[ip] {
			continue
		}
		seen[ip] = true
		if ip.Is6() {
			v6 = append(v6, ip)
		} else {
			v4 = append(v4, ip)
		}
	}
	out := make([]netip.Addr, 0, len(v6)+len(v4))
	for i := 0; i < len(v6) || i < len(v4); i++ {
		if i < len(v6) {
			out = append(out, v6[i])
		}
		if i < len(v4) {
			out = append(out, v4[i])
		}
	}
	return out
}

// Validate all DNS answers, then dial validated literal addresses with staggered
// Happy Eyeballs concurrency. Never use environment proxies.
func publicDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(addr)
	if e != nil {
		return nil, errFetchURL
	}
	var ips []netip.Addr
	if literal, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{literal}
	} else {
		ips, e = net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if e != nil || len(ips) == 0 {
			return nil, errFetchNetwork
		}
	}
	for _, ip := range ips {
		if !public(ip) {
			return nil, errFetchBlocked
		}
	}
	ordered := interleaveIPs(ips)
	if len(ordered) > 6 {
		ordered = ordered[:6]
	}
	dialCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	type dialRes struct {
		conn net.Conn
		err  error
	}
	ch := make(chan dialRes, len(ordered))
	d := net.Dialer{Timeout: 4 * time.Second}

	for idx, ip := range ordered {
		go func(i int, target netip.Addr) {
			if i > 0 {
				t := time.NewTimer(time.Duration(i) * 250 * time.Millisecond)
				select {
				case <-t.C:
				case <-dialCtx.Done():
					t.Stop()
					ch <- dialRes{err: dialCtx.Err()}
					return
				}
			}
			conn, err := d.DialContext(dialCtx, network, net.JoinHostPort(target.String(), port))
			ch <- dialRes{conn: conn, err: err}
		}(idx, ip)
	}

	for idx := range ordered {
		r := <-ch
		if r.err == nil && r.conn != nil {
			cancel()
			if rem := len(ordered) - 1 - idx; rem > 0 {
				go func(n int) {
					for range n {
						if extra := <-ch; extra.conn != nil {
							extra.conn.Close()
						}
					}
				}(rem)
			}
			return r.conn, nil
		}
	}
	return nil, errFetchNetwork
}

func redirect(req *http.Request, via []*http.Request) error {
	if len(via) > 5 || !webURL(req.URL) || via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
		return errFetchRedirect
	}
	req.Header.Del("Referer")
	return nil
}

var fetchSlots = make(chan struct{}, 3)

func fetchArticle(ctx context.Context, raw string) (Item, error) {
	c := &http.Client{
		Timeout:       18 * time.Second,
		CheckRedirect: redirect,
		Transport: &http.Transport{
			Proxy:                  nil, // Never use environment proxies to preserve SSRF guarantees.
			DialContext:            publicDial,
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: 64 << 10,
			TLSHandshakeTimeout:    8 * time.Second,
			ResponseHeaderTimeout:  12 * time.Second,
		},
	}
	return fetchArticleWithClient(ctx, raw, c, true)
}

func fetchArticleWithClient(ctx context.Context, raw string, c *http.Client, checkURL bool) (Item, error) {
	select {
	case fetchSlots <- struct{}{}:
		defer func() { <-fetchSlots }()
	default:
		return Item{}, errFetchBusy
	}
	u, e := url.Parse(raw)
	if e != nil || strings.Contains(raw, "\\") || (checkURL && !webURL(u)) || (!checkURL && (u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https"))) {
		return Item{}, errFetchURL
	}
	u.Fragment = ""
	req, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return Item{}, errFetchURL
	}
	req.Header.Set("User-Agent", "Shiori-AI/0.3 (+https://github.com/go-shiori/shiori)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,text/markdown;q=0.9,*/*;q=0.1")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	resp, e := c.Do(req)
	if e != nil {
		return Item{}, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Item{}, errFetchStatus
	}
	const limit = 4 << 20
	data, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil {
		return Item{}, errFetchNetwork
	}
	if len(data) > limit {
		return Item{}, errFetchTooLarge
	}
	finalURL := u
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL
	}
	item, e := parseFetchedContent(data, resp.Header.Get("Content-Type"), u, finalURL)
	if e != nil {
		return Item{}, e
	}
	return item, nil
}

func parseFetchedContent(raw []byte, contentType string, sourceURL, finalURL *url.URL) (Item, error) {
	mediaType, params := parseMediaType(contentType)
	if mediaType == "" {
		mediaType, _ = parseMediaType(http.DetectContentType(raw))
	}
	isHTML := mediaType == "text/html" || mediaType == "application/xhtml+xml"
	isText := mediaType == "text/plain" || mediaType == "text/markdown"
	if !isHTML && !isText {
		return Item{}, errFetchStatus
	}
	utf8Bytes, err := decodeToUTF8(raw, contentType, params["charset"], isHTML)
	if err != nil {
		return Item{}, errFetchReadable
	}
	b := Item{URL: sourceURL.String(), Title: sourceURL.Hostname()}
	if isText {
		b.Body = normalizeExtractedText(string(utf8Bytes))
	} else {
		title, body, err := parseHTMLArticle(utf8Bytes, finalURL)
		if err != nil {
			return Item{}, err
		}
		if title != "" {
			b.Title = prefix(title, 400)
		}
		b.Body = body
	}
	if b.Body == "" {
		return Item{}, errFetchReadable
	}
	return b, nil
}

func parseMediaType(contentType string) (string, map[string]string) {
	if strings.TrimSpace(contentType) == "" {
		return "", map[string]string{}
	}
	mt, params, err := mime.ParseMediaType(contentType)
	if err == nil {
		return strings.ToLower(mt), params
	}
	parts := strings.Split(contentType, ";")
	mt = strings.ToLower(strings.TrimSpace(parts[0]))
	params = map[string]string{}
	for _, p := range parts[1:] {
		k, v, ok := strings.Cut(p, "=")
		if ok {
			params[strings.ToLower(strings.TrimSpace(k))] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return mt, params
}

func decodeToUTF8(raw []byte, contentType, headerCharset string, isHTML bool) ([]byte, error) {
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		return raw[3:], nil
	}
	if bytes.HasPrefix(raw, []byte{0xFE, 0xFF}) || bytes.HasPrefix(raw, []byte{0xFF, 0xFE}) {
		enc, _, _ := charset.DetermineEncoding(raw, contentType)
		return enc.NewDecoder().Bytes(raw)
	}
	if headerCharset != "" {
		if enc, name := charset.Lookup(headerCharset); enc != nil {
			if name == "utf-8" {
				return raw, nil
			}
			return enc.NewDecoder().Bytes(raw)
		}
	}
	if isHTML {
		if metaCS := extractMetaCharset(raw); metaCS != "" {
			if enc, name := charset.Lookup(metaCS); enc != nil {
				if name == "utf-8" {
					return raw, nil
				}
				if !utf8.Valid(raw) {
					return enc.NewDecoder().Bytes(raw)
				}
			}
		}
	}
	if utf8.Valid(raw) {
		return raw, nil
	}
	enc, _, _ := charset.DetermineEncoding(raw, contentType)
	return enc.NewDecoder().Bytes(raw)
}

func extractMetaCharset(raw []byte) string {
	limit := min(len(raw), 64<<10)
	z := html.NewTokenizer(bytes.NewReader(raw[:limit]))
	for range 256 {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return ""
		case html.EndTagToken:
			name, _ := z.TagName()
			if strings.EqualFold(string(name), "head") {
				return ""
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			if !strings.EqualFold(string(name), "meta") || !hasAttr {
				continue
			}
			var cs, equiv, content string
			for {
				k, v, more := z.TagAttr()
				key := strings.ToLower(string(k))
				val := strings.TrimSpace(string(v))
				switch key {
				case "charset":
					cs = val
				case "http-equiv":
					equiv = strings.ToLower(val)
				case "content":
					content = val
				}
				if !more {
					break
				}
			}
			if cs != "" {
				return cs
			}
			if equiv == "content-type" && content != "" {
				_, params := parseMediaType(content)
				if params["charset"] != "" {
					return params["charset"]
				}
			}
		}
	}
	return ""
}

func parseHTMLArticle(utf8Data []byte, pageURL *url.URL) (string, string, error) {
	var title, body string
	article, err := readability.FromReader(bytes.NewReader(utf8Data), pageURL)
	if err == nil && article.Node != nil {
		title = strings.TrimSpace(article.Title())
		var buf strings.Builder
		if article.RenderText(&buf) == nil {
			body = normalizeExtractedText(buf.String())
		}
	}
	if body == "" || title == "" {
		fbTitle, fbBody := fallbackExtractHTML(utf8Data)
		if title == "" {
			title = fbTitle
		}
		if body == "" {
			body = fbBody
		}
	}
	if body == "" {
		return "", "", errFetchReadable
	}
	return title, body, nil
}

func fallbackExtractHTML(utf8Data []byte) (string, string) {
	doc, err := html.Parse(bytes.NewReader(utf8Data))
	if err != nil {
		return "", ""
	}
	var title, h1 string
	var primaries []*html.Node
	var bodyNode *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "title":
				if title == "" {
					title = strings.Join(strings.Fields(collectText(n, false)), " ")
				}
				return
			case "h1":
				if h1 == "" {
					h1 = strings.Join(strings.Fields(collectText(n, false)), " ")
				}
			case "article", "main":
				primaries = append(primaries, n)
			case "body":
				if bodyNode == nil {
					bodyNode = n
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if title == "" {
		title = h1
	}
	var parts []string
	for _, p := range primaries {
		if txt := normalizeExtractedText(collectText(p, true)); txt != "" {
			parts = append(parts, txt)
		}
	}
	if len(parts) > 0 {
		return title, strings.Join(parts, "\n\n")
	}
	target := bodyNode
	if target == nil {
		target = doc
	}
	if txt := normalizeExtractedText(collectText(target, true)); txt != "" {
		return title, txt
	}
	return title, normalizeExtractedText(collectText(target, false))
}

func collectText(root *html.Node, skipChrome bool) string {
	var b strings.Builder
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			b.WriteString(n.Data)
		case html.ElementNode:
			tag := strings.ToLower(n.Data)
			switch tag {
			case "script", "style", "noscript", "template", "svg", "iframe", "object", "embed", "canvas", "head":
				return
			case "nav", "footer", "aside", "form", "button":
				if skipChrome {
					return
				}
			case "br", "hr":
				b.WriteByte('\n')
				return
			}
			block := isBlockTag(tag)
			if block {
				b.WriteByte('\n')
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				visit(c)
			}
			if block {
				b.WriteByte('\n')
			}
		default:
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				visit(c)
			}
		}
	}
	visit(root)
	return b.String()
}

func isBlockTag(tag string) bool {
	switch tag {
	case "p", "div", "section", "article", "main", "header", "footer", "aside",
		"h1", "h2", "h3", "h4", "h5", "h6", "li", "ul", "ol", "blockquote",
		"pre", "table", "tr", "dt", "dd", "figcaption":
		return true
	}
	return false
}

func normalizeExtractedText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var out []string
	for _, line := range strings.Split(s, "\n") {
		clean := strings.Join(strings.Fields(line), " ")
		if clean != "" {
			out = append(out, clean)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func prefix(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i] + "…"
		}
		n--
	}
	return s
}

func extract(body string) Analysis {
	points := []string{}
	for _, line := range strings.FieldsFunc(prefix(body, 3000), func(r rune) bool { return r == '\n' || r == '。' || r == '！' || r == '？' }) {
		if s := strings.TrimSpace(line); s != "" {
			points = append(points, prefix(s, 120))
			if len(points) == 3 {
				break
			}
		}
	}
	return Analysis{Summary: prefix(strings.Join(strings.Fields(prefix(body, 600)), " "), 200), Category: "离线摘录", Tags: []string{}, Points: points}
}

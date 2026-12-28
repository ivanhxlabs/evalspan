package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const (
	defaultPageLimit = 50
	minPageLimit     = 1
	maxPageLimit     = 200
	cursorVersion    = 1
)

type pageCursor struct {
	Version  int    `json:"v"`
	Action   string `json:"a"`
	Scope    string `json:"s"`
	View     string `json:"w"`
	Filters  string `json:"f"`
	Snapshot string `json:"h"`
	Offset   int    `json:"o"`
	Limit    int    `json:"l"`
}

func encodeCursor(c pageCursor) (string, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func decodeCursor(token string) (pageCursor, *Error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return pageCursor{}, invalidCursor("cursor isn't valid")
	}
	var cur pageCursor
	if err := strictjson.DecodeRecord(raw, &cur); err != nil {
		return pageCursor{}, invalidCursor("cursor isn't valid")
	}
	if cur.Version != cursorVersion || cur.Offset < 0 || cur.Limit < minPageLimit || cur.Limit > maxPageLimit || cur.Action == "" || cur.View == "" || cur.Snapshot == "" {
		return pageCursor{}, invalidCursor("cursor isn't valid")
	}
	return cur, nil
}

func invalidCursor(message string) *Error {
	e := invalid("cursor_invalid", "%s", message)
	e.NextAction = "Run the command again without --cursor to start from the first page."
	return e
}

func resultsChangedError() *Error {
	e := invalid("results_changed", "results changed since the previous page; start again without --cursor")
	e.NextAction = "Run the command again without --cursor to start from the first page."
	return e
}

func resolvePage(action, scope, defaultView, filtersHash, snapshot string, total int, reqLimit *int, reqCursor string) (view string, offset, limit int, err *Error) {
	view = defaultView
	limit = defaultPageLimit
	if reqLimit != nil {
		limit = *reqLimit
	}
	if reqCursor == "" {
		return view, 0, limit, nil
	}
	cur, e := decodeCursor(reqCursor)
	if e != nil {
		return "", 0, 0, e
	}
	if cur.Action != action || cur.Scope != scope {
		return "", 0, 0, invalidCursor("cursor is for a different command or ID")
	}
	if cur.View != defaultView {
		return "", 0, 0, invalidCursor("cursor is for a different view")
	}
	if cur.Filters != filtersHash {
		return "", 0, 0, invalidCursor("cursor doesn't match the requested filters")
	}
	if cur.Snapshot != snapshot {
		return "", 0, 0, resultsChangedError()
	}
	if cur.Offset > total {
		return "", 0, 0, invalidCursor("cursor offset is out of range")
	}
	view = cur.View
	offset = cur.Offset
	if reqLimit == nil {
		limit = cur.Limit
	}
	return view, offset, limit, nil
}

func buildPageInfo(action, scope, view, filtersHash, snapshot string, offset, limit, returned, total int) (*PageInfo, *Error) {
	info := &PageInfo{
		Limit:    limit,
		Returned: returned,
		Total:    total,
	}
	nextOffset := offset + returned
	if nextOffset < total {
		token, err := encodeCursor(pageCursor{
			Version:  cursorVersion,
			Action:   action,
			Scope:    scope,
			View:     view,
			Filters:  filtersHash,
			Snapshot: snapshot,
			Offset:   nextOffset,
			Limit:    limit,
		})
		if err != nil {
			return nil, internal("cursor_error", "can't encode page cursor: %v", err)
		}
		info.NextCursor = token
	}
	return info, nil
}

func formatPageFooter(b *strings.Builder, p *PageInfo) {
	if p == nil || p.NextCursor == "" {
		return
	}
	_, _ = b.WriteString(fmt.Sprintf("\nShowing %d of %d item(s). Next page: --cursor %s\n", p.Returned, p.Total, p.NextCursor))
}

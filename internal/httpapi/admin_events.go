package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/events"
)

const defaultEventLimit = 50

// event writes e to the event log. A failure is logged and never fails
// the request that caused it.
func (a *API) event(ctx context.Context, e events.Event) {
	if err := a.events.Add(context.WithoutCancel(ctx), e); err != nil {
		a.log.Warn("writing event failed", "kind", e.Kind, "err", err)
	}
}

// listEvents: GET /admin/api/v1/events?limit= gives the newest events
// first (default 50, at most 200) for the "Recent" list, with the server
// time (now) to show them relative to.
func (a *API) listEvents(w http.ResponseWriter, r *http.Request) {
	limit := defaultEventLimit
	if s := r.URL.Query().Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidPaging, "limit must be a non-negative number")
			return
		}
		if n > 0 {
			limit = n
		}
	}
	list, err := a.events.List(r.Context(), limit)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Now    time.Time      `json:"now"`
		Events []events.Event `json:"events"`
	}{a.now().UTC(), list})
}

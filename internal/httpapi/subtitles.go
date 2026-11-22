package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flowan/yomi-server/internal/catalog"
	"github.com/flowan/yomi-server/internal/play"
	"github.com/flowan/yomi-server/internal/probe"
)

const (
	subtitleTimeout    = 15 * time.Minute // grote 4K-remuxen moeten helemaal gelezen worden
	maxSubtitleSize    = 16 << 20
	maxSubtitleWorkers = 2
)

// isTextTrack: alleen deze sporen krijgen een WebVTT-URL; dezelfde regel als play.Decide.
func isTextTrack(s probe.Subtitle) bool { return !s.Image && play.IsTextSubtitle(s.Codec) }

// subtitleCache zet tekstondertitels één keer per (bestand, spoor) om naar
// WebVTT en bewaart het resultaat op schijf. Gelijktijdige verzoeken voor
// dezelfde sleutel delen één extractie; er lopen er hooguit
// maxSubtitleWorkers tegelijk. Een extractie hangt niet aan het verzoek dat
// hem startte: een tv die afhaakt laat het werk voor de volgende staan.
type subtitleCache struct {
	dir string
	run SubtitleFunc
	sem chan struct{}

	mu       sync.Mutex
	inflight map[string]*subtitleJob
}

type subtitleJob struct {
	done chan struct{}
	err  error // gezet vóór close(done)
}

func newSubtitleCache(dir string, run SubtitleFunc) *subtitleCache {
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "yomi-subs")
	}
	return &subtitleCache{dir: dir, run: run, sem: make(chan struct{}, maxSubtitleWorkers), inflight: map[string]*subtitleJob{}}
}

func (c *subtitleCache) path(fileID int64, index int) string {
	return filepath.Join(c.dir, fmt.Sprintf("%d-%d.vtt", fileID, index))
}

func exists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// start begint (zo nodig) de extractie en geeft de lopende of al klare taak.
func (a *API) startSubtitle(fileID int64, index int, src string) *subtitleJob {
	c := a.subs
	key := c.path(fileID, index)
	c.mu.Lock()
	defer c.mu.Unlock()
	if j, ok := c.inflight[key]; ok {
		return j
	}
	j := &subtitleJob{done: make(chan struct{})}
	if exists(key) {
		close(j.done)
		return j
	}
	c.inflight[key] = j
	a.background(func(base context.Context) {
		defer func() {
			c.mu.Lock()
			delete(c.inflight, key)
			c.mu.Unlock()
			close(j.done)
		}()
		select {
		case c.sem <- struct{}{}:
			defer func() { <-c.sem }()
		case <-base.Done():
			j.err = base.Err()
			return
		}
		ctx, cancel := context.WithTimeout(base, subtitleTimeout)
		defer cancel()
		j.err = c.extract(ctx, src, index, key)
		if j.err != nil {
			a.log.Warn("ondertitel omzetten mislukt", "bestand", fileID, "spoor", index, "err", j.err)
		}
	})
	return j
}

// extract schrijft naar een tijdelijk bestand en hernoemt pas bij succes,
// zodat de cache nooit een half bestand bevat.
func (c *subtitleCache) extract(ctx context.Context, src string, index int, dst string) error {
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.dir, ".tmp-*.vtt")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op na rename
	err = c.run(ctx, src, index, &limitWriter{w: tmp, n: maxSubtitleSize})
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if len(p) > l.n {
		return 0, errors.New("ondertitel te groot")
	}
	l.n -= len(p)
	return l.w.Write(p)
}

// subtitles: GET /api/v1/subtitles/{fileId}/{index}.vtt?t=<sessietoken>
// levert een tekstondertitelspoor als WebVTT, uit de cache of na
// omzetting (die bij POST /play met een gekozen tekstspoor al begint). Het
// verzoek wacht op de omzetting zolang de client wacht.
//
// Tijden: de cues staan in mediatijd (vanaf het begin van het bestand),
// terwijl de stroom bij startSeconds begint (streamtijd 0 = startSeconds).
// De app trekt startSeconds van de cue-tijden af (of verschuift de track).
func (a *API) subtitles(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.urlIdentity(w, r, r.URL.Query().Get("t")); !ok {
		return
	}
	fileID, err := strconv.ParseInt(r.PathValue("fileId"), 10, 64)
	idxStr, isVTT := strings.CutSuffix(r.PathValue("name"), ".vtt")
	index, err2 := strconv.Atoi(idxStr)
	if err != nil || err2 != nil || !isVTT {
		writeError(w, http.StatusNotFound, "ondertitel niet gevonden")
		return
	}
	f, err := a.catalog.FileByID(r.Context(), fileID)
	if errors.Is(err, catalog.ErrNotFound) || (err == nil && f.Problem != "") {
		writeError(w, http.StatusNotFound, "ondertitel niet gevonden")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if !slices.ContainsFunc(f.Info.Subtitles, func(s probe.Subtitle) bool { return s.Index == index && isTextTrack(s) }) {
		writeError(w, http.StatusNotFound, "ondertitel niet gevonden (of het is een beeld-ondertitel)")
		return
	}
	j := a.startSubtitle(fileID, index, f.Path)
	select {
	case <-j.done:
	case <-r.Context().Done():
		return
	}
	if j.err != nil {
		writeError(w, http.StatusBadGateway, "ondertitel kon niet worden omgezet")
		return
	}
	vtt, err := os.Open(a.subs.path(fileID, index))
	if err != nil {
		writeError(w, http.StatusBadGateway, "ondertitel kon niet worden omgezet")
		return
	}
	defer vtt.Close()
	fi, err := vtt.Stat()
	if err != nil {
		a.internal(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	http.ServeContent(w, r, "", fi.ModTime(), vtt)
}

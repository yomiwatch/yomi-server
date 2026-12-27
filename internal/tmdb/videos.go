package tmdb

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// video is one entry of /movie/{id}/videos or /tv/{id}/videos.
type video struct {
	Key      string `json:"key"`
	Site     string `json:"site"`
	Type     string `json:"type"`
	Official bool   `json:"official"`
	Lang     string `json:"iso_639_1"`
}

var youTubeKey = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)

// TrailerKey returns the YouTube key of the best trailer of a movie (kind
// "movie") or series ("series"), "" when it has none: a trailer before a
// teaser (clips and the rest never), then official, then in the metadata
// language, then English or without a language.
func (c *Client) TrailerKey(ctx context.Context, kind string, tmdbID int64) (string, error) {
	path := fmt.Sprintf("/movie/%d/videos", tmdbID)
	if kind == "series" {
		path = fmt.Sprintf("/tv/%d/videos", tmdbID)
	}
	lang := strings.ToLower(strings.SplitN(c.Language(), "-", 2)[0])
	var r struct {
		Results []video `json:"results"`
	}
	if err := c.get(ctx, path, url.Values{"include_video_language": {lang + ",en,null"}}, &r); err != nil {
		return "", err
	}
	return pickTrailer(r.Results, lang), nil
}

func pickTrailer(videos []video, lang string) string {
	best, bestScore := "", -1
	for _, v := range videos {
		if !strings.EqualFold(v.Site, "YouTube") || !youTubeKey.MatchString(v.Key) {
			continue
		}
		s := 0
		switch v.Type {
		case "Trailer":
			s += 100
		case "Teaser":
		default:
			continue
		}
		if v.Official {
			s += 10
		}
		switch l := strings.ToLower(v.Lang); {
		case lang != "" && l == lang:
			s += 5
		case l == "en" || l == "":
			s += 2
		}
		if s > bestScore {
			best, bestScore = v.Key, s
		}
	}
	return best
}

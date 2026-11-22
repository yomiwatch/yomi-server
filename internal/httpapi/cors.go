package httpapi

import "net/http"

// cors zet de CORS- en Private Network Access-headers die de tv-app (een
// webpagina op een ander adres) nodig heeft. Elk OPTIONS-verzoek is een
// preflight en krijgt direct 204, vóór routering en authenticatie; elk
// ander antwoord (ook fouten, playlists, segmenten, ondertitels en
// afbeeldingen) krijgt Access-Control-Allow-Origin: *. De tv-API gebruikt
// nooit cookies, dus * is veilig.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "authorization, content-type")
			h.Set("Access-Control-Allow-Private-Network", "true")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

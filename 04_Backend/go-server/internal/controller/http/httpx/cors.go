package httpx

import (
	"net/http"
	"net/url"
	"strings"
)

// CORS mirrors the Ktor CORS plugin the Kotlin server installed for its API:
// allowed headers Content-Type and Authorization, default methods GET, POST and HEAD,
// any host when hosts is empty (dev only), otherwise https://<host> for each listed host.
// A cross-origin request from any other origin is refused with 403, as Ktor did.
func CORS(hosts []string) func(http.Handler) http.Handler {
	allowed := map[string]bool{}
	for _, h := range hosts {
		allowed["https://"+strings.ToLower(h)] = true
	}
	anyHost := len(hosts) == 0
	methods := map[string]bool{"GET": true, "POST": true, "HEAD": true}
	headers := map[string]bool{"content-type": true, "authorization": true,
		"accept": true, "accept-language": true, "content-language": true}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == "" || sameOrigin(origin, r) {
				next.ServeHTTP(w, r)
				return
			}
			ok := anyHost || allowed[strings.ToLower(origin)]
			if !ok {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			h := w.Header()
			if anyHost {
				h.Set("Access-Control-Allow-Origin", "*")
			} else {
				h.Set("Access-Control-Allow-Origin", origin)
				h.Add("Vary", "Origin")
			}
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				if !methods[strings.ToUpper(r.Header.Get("Access-Control-Request-Method"))] {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				for _, rh := range strings.Split(r.Header.Get("Access-Control-Request-Headers"), ",") {
					rh = strings.ToLower(strings.TrimSpace(rh))
					if rh != "" && !headers[rh] {
						w.WriteHeader(http.StatusForbidden)
						return
					}
				}
				h.Set("Access-Control-Allow-Methods", "GET, HEAD, POST")
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				h.Set("Access-Control-Max-Age", "86400")
				w.WriteHeader(http.StatusOK)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func sameOrigin(origin string, r *http.Request) bool {
	u, err := url.Parse(origin)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

package browserhost

import (
	"embed"
	"net"
	"net/http"
	"time"
)

//go:embed controller/*
var assets embed.FS

func ServeController(port string) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:"+port)
	if err != nil {
		return err
	}
	defer listener.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", controllerAsset("index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /controller.js", controllerAsset("controller.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /locale.js", controllerAsset("locale.js", "text/javascript; charset=utf-8"))
	server := http.Server{Handler: mux, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, MaxHeaderBytes: 4096}
	return server.Serve(listener)
}

func controllerAsset(name, mime string) http.HandlerFunc {
	content, err := assets.ReadFile("controller/" + name)
	if err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", mime)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; connect-src https: http://127.0.0.1:*; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
		_, _ = w.Write(content)
	}
}

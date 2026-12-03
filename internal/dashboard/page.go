package dashboard

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// web/dist is the page's build (make build runs npm run build in web/). It
// holds only .keep when the Go code is built without it.
//
//go:embed all:web/dist
var dist embed.FS

// noBuild is served in place of the page when the binary was built without it.
const noBuild = `<!doctype html>
<html lang="pt-BR"><head><meta charset="utf-8"><title>Fábrica · painel</title></head>
<body style="font: 15px system-ui, sans-serif; padding: 2em">
<h1>O painel não foi construído</h1>
<p>Este binário foi compilado sem a página. Rode <code>make build</code> ou <code>make install</code> no factory, que constrói <code>internal/dashboard/web</code> antes do Go.</p>
<p>A API continua em <a href="/api/factories">/api/</a>.</p>
</body></html>
`

// pageHandler serves the page's files, and its index.html for any other path,
// since the page routes in the browser. Paths under /api/ are never the page.
func pageHandler(files fs.FS, token string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "no such route")
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if info, err := fs.Stat(files, name); err == nil && !info.IsDir() && name != "index.html" && !strings.HasPrefix(path.Base(name), ".") {
			if strings.HasPrefix(name, "assets/") {
				// Vite names the assets by their content.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.ServeFileFS(w, r, files, name)
			return
		}
		index, err := fs.ReadFile(files, "index.html")
		if err != nil {
			index = []byte(noBuild)
		}
		// The page reads its token from here for the POSTs.
		meta := `<meta name="factory-token" content="` + token + `">`
		index = []byte(strings.Replace(string(index), "</head>", meta+"\n</head>", 1))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	}
}

func pageFiles() fs.FS {
	files, err := fs.Sub(dist, "web/dist")
	if err != nil {
		panic(err)
	}
	return files
}

package dashboard

import (
	"context"
	"net/http"
	"strings"
)

// v1Call is the operation of the v1 API that a request is, with the values its path gives.
type v1Call struct {
	operation *v1Operation
	params    map[string]string
}

type v1CallKey struct{}

// v1CallOf is the operation a request came in as, or nil for a request that is not one of v1's.
func v1CallOf(r *http.Request) *v1Call {
	call, _ := r.Context().Value(v1CallKey{}).(*v1Call)
	return call
}

// withV1Call says in the request's context which operation it is, before the request is rewritten for its handler.
func withV1Call(r *http.Request) *http.Request {
	call := matchV1Operation(r.Method, r.URL.Path)
	if call == nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), v1CallKey{}, call))
}

// matchV1Operation finds the operation a request is. A word of the path that is the operation's own goes before one that
// is a name, so /databases/restore is not the database called restore.
func matchV1Operation(method, path string) *v1Call {
	switch method {
	case http.MethodHead:
		method = http.MethodGet
	case http.MethodPut:
		method = http.MethodPatch
	}
	segments := strings.Split(strings.Trim(strings.TrimPrefix(path, v1Prefix), "/"), "/")
	var best *v1Call
	bestWords := -1
	for i := range v1Operations {
		operation := &v1Operations[i]
		if operation.Method != method {
			continue
		}
		params, words, ok := matchV1Path(operation.Path, segments)
		if ok && words > bestWords {
			best, bestWords = &v1Call{operation: operation, params: params}, words
		}
	}
	return best
}

func matchV1Path(pattern string, segments []string) (params map[string]string, words int, ok bool) {
	parts := strings.Split(strings.Trim(pattern, "/"), "/")
	if len(parts) != len(segments) {
		return nil, 0, false
	}
	params = map[string]string{}
	for i, part := range parts {
		if name, found := strings.CutPrefix(part, "{"); found {
			if segments[i] == "" {
				return nil, 0, false
			}
			params[strings.TrimSuffix(name, "}")] = segments[i]
			continue
		}
		if part != segments[i] {
			return nil, 0, false
		}
		words++
	}
	return params, words, true
}

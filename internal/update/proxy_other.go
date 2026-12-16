//go:build !windows

package update

import (
	"net/http"
	"net/url"
)

func platformProxy(*http.Request) (*url.URL, error) { return nil, nil }

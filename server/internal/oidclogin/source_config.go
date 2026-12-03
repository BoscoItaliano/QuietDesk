package oidclogin

import (
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"os"

	"quietdesk/account/wire"
)

func readSourceFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errProvider
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errProvider
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errProvider
	}
	return data, nil
}

func readSourceConfig(path string, dest any) error {
	data, err := readSourceFile(path, 1<<20)
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(dest) != nil || d.Decode(new(any)) != io.EOF {
		return errProvider
	}
	return nil
}

func sourceOrigin(publicURL string) (*url.URL, error) {
	if !httpsURL(publicURL) {
		return nil, errProvider
	}
	origin, _ := url.Parse(publicURL)
	if (origin.Path != "" && origin.Path != "/") || origin.RawQuery != "" || origin.ForceQuery {
		return nil, errProvider
	}
	origin.RawPath = ""
	return origin, nil
}

func addSource(registry *Registry, p *Provider) (*Registry, error) {
	if !providerID.MatchString(p.ID) || p.Name == "" || !wire.ValidUUID(p.Organization) || registry.Get(p.ID) != nil {
		return nil, errProvider
	}
	if registry == nil {
		registry = &Registry{providers: make(map[string]*Provider)}
	}
	for _, existing := range registry.List() {
		if existing.Organization == p.Organization && existing.Issuer == p.Issuer {
			return nil, errProvider
		}
	}
	registry.providers[p.ID] = p
	registry.ids = append(registry.ids, p.ID)
	return registry, nil
}

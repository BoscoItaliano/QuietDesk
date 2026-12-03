package oidclogin

import (
	"encoding/base64"
	"errors"
	"strings"

	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"
)

const SAMLCallbackPath = "/saml/acs"

type samlConfig struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Organization string `json:"organization"`
	EntityID     string `json:"sp_entity_id"`
	IDPEntityID  string `json:"idp_entity_id"`
	MetadataFile string `json:"idp_metadata_file"`
}

func LoadSAML(path, publicURL string, registry *Registry) (*Registry, error) {
	if path == "" {
		return registry, nil
	}
	invalid := errors.New("invalid SAML configuration")
	var configs []samlConfig
	origin, err := sourceOrigin(publicURL)
	if err != nil || readSourceConfig(path, &configs) != nil {
		return nil, invalid
	}
	for _, c := range configs {
		metadataXML, err := readSourceFile(c.MetadataFile, 1<<20)
		if err != nil {
			return nil, invalid
		}
		metadata, err := samlsp.ParseMetadataByEntityID(metadataXML, c.IDPEntityID)
		if err != nil || metadata.EntityID != c.IDPEntityID || len(metadata.IDPSSODescriptors) == 0 ||
			c.IDPEntityID == "" || !httpsURL(c.EntityID) {
			return nil, invalid
		}
		origin.Path = SAMLCallbackPath + "/" + c.ID
		sp := &saml.ServiceProvider{EntityID: c.EntityID, AcsURL: *origin, IDPMetadata: metadata,
			AuthnNameIDFormat: saml.PersistentNameIDFormat, RejectSHA1Signatures: true, RejectExpiredIDPMetadata: true}
		if !httpsURL(sp.GetSSOBindingLocation(saml.HTTPRedirectBinding)) {
			return nil, invalid
		}
		registry, err = addSource(registry, &Provider{ID: c.ID, Name: c.Name, Organization: c.Organization,
			Issuer: "urn:quietdesk:saml:" + c.IDPEntityID, ClientID: c.EntityID, SAML: sp})
		if err != nil {
			return nil, invalid
		}
	}
	return registry, nil
}

func (p *Provider) SAMLStart(state string) (string, string, error) {
	sp := p.SAML
	req, err := sp.MakeAuthenticationRequest(sp.GetSSOBindingLocation(saml.HTTPRedirectBinding), saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		return "", "", errProvider
	}
	redirect, err := req.Redirect(state, sp)
	if err != nil {
		return "", "", errProvider
	}
	return req.ID, redirect.String(), nil
}

func (p *Provider) SAMLIdentity(encoded, requestID string) (Identity, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return Identity{}, errProvider
	}
	a, err := p.SAML.ParseXMLResponse(data, []string{requestID}, p.SAML.AcsURL)
	if err != nil || a.Signature == nil || a.Subject == nil || a.Subject.NameID == nil || len(a.AuthnStatements) == 0 {
		return Identity{}, errProvider
	}
	name := a.Subject.NameID
	if name.Format != string(saml.PersistentNameIDFormat) || name.Value == "" || len(name.Value) > 255 ||
		strings.TrimSpace(name.Value) != name.Value ||
		(name.NameQualifier != "" && name.NameQualifier != p.SAML.IDPMetadata.EntityID) ||
		(name.SPNameQualifier != "" && name.SPNameQualifier != p.SAML.EntityID) {
		return Identity{}, errProvider
	}
	return Identity{Subject: name.Value}, nil
}

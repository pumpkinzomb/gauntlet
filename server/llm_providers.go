package server

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

// LLMProviderDTO is a provider as the API returns it: the key only as a hint,
// the headers only as a set flag and the proxy masked.
type LLMProviderDTO struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Format           string `json:"format"`
	BaseURL          string `json:"base_url"`
	Proxy            string `json:"proxy"`
	ProxySet         bool   `json:"proxy_set"`
	APIKeyHint       string `json:"api_key_hint"`
	CustomHeadersSet bool   `json:"custom_headers_set"`
	UserAgent        string `json:"user_agent"`
	ProfileCount     int    `json:"profile_count"`
}

func llmProviderDTO(p *db.LLMProvider) LLMProviderDTO {
	return LLMProviderDTO{
		ID:               i64s(p.ID),
		Name:             p.Name,
		Format:           p.Format,
		BaseURL:          p.BaseURL,
		Proxy:            maskedSecret(p.Proxy),
		ProxySet:         p.Proxy != "",
		APIKeyHint:       p.APIKeyHint,
		CustomHeadersSet: p.CustomHeadersSet,
		UserAgent:        p.UserAgent,
		ProfileCount:     p.ProfileCount,
	}
}

var llmProviderFormats = []string{"openai", "anthropic", "openai-responses", "ollama", "bedrock-gateway"}

func (s *Server) pgListProviders(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	providers, err := pg.ListProviders()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]LLMProviderDTO, 0, len(providers))
	for _, p := range providers {
		out = append(out, llmProviderDTO(p))
	}
	writeJSON(w, 200, map[string]any{"providers": out})
}

// loadProvider reads the {id} provider, answering 404 itself.
func loadProvider(w http.ResponseWriter, r *http.Request, pg *db.DB) *db.LLMProvider {
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 404, db.ErrLLMProviderNotFound.Error())
		return nil
	}
	p, err := pg.ProviderByID(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return nil
	}
	if p == nil {
		writeErr(w, 404, db.ErrLLMProviderNotFound.Error())
		return nil
	}
	return p
}

func (s *Server) pgGetProvider(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	if p := loadProvider(w, r, pg); p != nil {
		writeJSON(w, 200, llmProviderDTO(p))
	}
}

func (s *Server) pgCreateProvider(w http.ResponseWriter, r *http.Request) {
	if pg := s.pg(w); pg != nil {
		s.saveProvider(w, r, pg, nil)
	}
}

func (s *Server) pgUpdateProvider(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	if stored := loadProvider(w, r, pg); stored != nil {
		s.saveProvider(w, r, pg, stored)
	}
}

// saveProvider creates (stored == nil) or updates a provider. On update an
// omitted field keeps the stored value, and so does a blank api_key or
// custom_headers as long as the route stays the same.
func (s *Server) saveProvider(w http.ResponseWriter, r *http.Request, pg *db.DB, stored *db.LLMProvider) {
	var body struct {
		Name               *string `json:"name"`
		Format             *string `json:"format"`
		BaseURL            *string `json:"base_url"`
		Proxy              *string `json:"proxy"`
		UserAgent          *string `json:"user_agent"`
		APIKey             string  `json:"api_key"`
		CustomHeaders      string  `json:"custom_headers"`
		ClearCustomHeaders bool    `json:"clear_custom_headers"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var p db.LLMProvider
	if stored != nil {
		p = *stored
		// What is filled in below from stored must still be stored at write time.
		p.Expected = stored
	}
	if stored != nil && body.Proxy != nil && isMaskedSecret(*body.Proxy) {
		body.Proxy = nil // the form echoes the masked proxy: keep it
	}
	for _, f := range []struct {
		in  *string
		out *string
	}{{body.Name, &p.Name}, {body.Format, &p.Format}, {body.BaseURL, &p.BaseURL}, {body.Proxy, &p.Proxy}, {body.UserAgent, &p.UserAgent}} {
		if f.in != nil {
			*f.out = *f.in
		}
	}
	p.APIKey = strings.TrimSpace(body.APIKey)
	p.CustomHeaders = body.CustomHeaders
	p.ClearCustomHeaders = body.ClearCustomHeaders
	p.ClearExtraBody = false

	if strings.TrimSpace(p.Name) == "" {
		writeErr(w, 400, "name is required")
		return
	}
	if !slices.Contains(llmProviderFormats, p.Format) {
		writeErr(w, 400, "format must be one of: "+strings.Join(llmProviderFormats, ", "))
		return
	}
	if isMaskedSecret(p.Proxy) && (stored == nil || p.Proxy != stored.Proxy) {
		writeErr(w, 400, "proxy is a masked placeholder but no stored proxy to keep; enter the proxy or clear it")
		return
	}
	bedrock := p.Format == "bedrock-gateway"
	if !bedrock && p.CustomHeaders != "" {
		writeErr(w, 400, "custom headers require the Bedrock gateway format")
		return
	}
	ua, err := agent.ValidateUserAgent(p.UserAgent)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p.UserAgent = ua

	// Secrets stay with the provider, endpoint and proxy they were saved for.
	if stored != nil {
		if sameLLMRoute(p.Format, p.BaseURL, p.Proxy, stored.Format, stored.BaseURL, stored.Proxy) {
			if p.APIKey == "" {
				p.APIKey = stored.APIKey
			}
			if bedrock && p.CustomHeaders == "" && !p.ClearCustomHeaders {
				p.CustomHeaders = stored.CustomHeaders
			}
		} else {
			if p.APIKey == "" {
				if bedrock {
					writeErr(w, 400, "enter the bearer token when changing the Bedrock gateway endpoint or proxy")
					return
				}
				if stored.APIKey != "" {
					writeErr(w, 400, "enter the API key when changing the provider, base URL or proxy; the saved key is only sent over the route it was saved for")
					return
				}
			}
			if p.CustomHeaders == "" {
				p.ClearCustomHeaders = true
			}
			p.ClearExtraBody = true
		}
	}
	if err := s.checkModelRoute(r.Context(), agent.ConfigFrom(p.Format, "", p.BaseURL, "", p.Proxy)); err != nil {
		writeErr(w, 400, err.Error())
		return
	}

	// The gateway checks a profile save runs, so a provider is not stored unusable.
	// The model is the profile's; any placeholder passes its check.
	if bedrock {
		validate := agent.ConfigFrom(p.Format, "model", p.BaseURL, p.APIKey, p.Proxy)
		validate.CustomHeaders = p.CustomHeaders
		if _, err := validate.NewProvider(); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}

	id, cleared, err := pg.SaveProvider(&p)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrLLMProviderNameConflict):
			writeErr(w, 409, err.Error())
		case errors.Is(err, db.ErrLLMProviderIncompatible), errors.Is(err, db.ErrLLMProviderChanged):
			writeErr(w, 409, err.Error())
		case errors.Is(err, db.ErrLLMProviderNotFound):
			writeErr(w, 404, err.Error())
		default:
			writeErr(w, 500, err.Error())
		}
		return
	}
	resp := map[string]any{"id": id}
	if stored != nil {
		if len(cleared) > 0 {
			resp["cleared_extra_body"] = cleared
		}
		// Every profile of this provider may be cached with the old connection.
		s.invalidateProfileAgents()
		resp["active_profile_reload"] = s.reapplyActiveProfile()
	}
	writeJSON(w, 200, resp)
}

func (s *Server) pgDeleteProvider(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, _ := pathInt(r, "id")
	if err := pg.DeleteProvider(id); err != nil {
		switch {
		case errors.Is(err, db.ErrLLMProviderInUse):
			writeErr(w, 409, err.Error()+"; delete them or move them to another provider first")
		case errors.Is(err, db.ErrLLMProviderNotFound):
			writeErr(w, 404, err.Error())
		default:
			writeErr(w, 500, err.Error())
		}
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": id})
}

// connectionSource returns the connection a draft is tested with: the named
// provider's, else the stored profile's (which may be nil).
func (s *Server) connectionSource(stored *db.LLMProfile, providerID *int64) (*db.LLMProfile, error) {
	if providerID == nil || *providerID == 0 {
		return stored, nil
	}
	p, err := s.m.pg.ProviderByID(*providerID)
	if err != nil || p == nil {
		return nil, errors.New("saved provider unavailable")
	}
	return &db.LLMProfile{ProviderID: p.ID, Format: p.Format, BaseURL: p.BaseURL, Proxy: p.Proxy,
		APIKey: p.APIKey, CustomHeaders: p.CustomHeaders, UserAgent: p.UserAgent}, nil
}

// linkProfileProvider settles where a saved profile's connection comes from and
// fills p's connection fields from it. It returns the provider when the profile
// names one (provider_id, or a model-only update), and nil for the older inline
// shape, which db.SaveProfile turns into a provider. status is 0 on success.
//
// Either way p.Expected records the connection the handler goes on to validate
// against, so the save fails if it has changed by the time of the write.
func linkProfileProvider(pg *db.DB, p *db.LLMProfile, stored *db.LLMProfile, inlineSecrets bool) (provider *db.LLMProvider, status int, err error) {
	inline := inlineSecrets || p.Format != "" || p.BaseURL != "" || p.Proxy != "" || p.UserAgent != ""
	id := p.ProviderID
	if id == 0 && !inline && stored != nil {
		id = stored.ProviderID
		p.KeepProvider = true
	}
	if id == 0 {
		if p.Format == "" {
			return nil, 400, db.ErrLLMProviderRequired
		}
		if stored != nil {
			p.Expected = stored.Connection()
		}
		return nil, 0, nil
	}
	provider, err = pg.ProviderByID(id)
	if err != nil {
		return nil, 500, err
	}
	if provider == nil {
		return nil, 400, db.ErrLLMProviderNotFound
	}
	// Echoing the provider's own values back is fine; anything else would be
	// dropped silently, so refuse it.
	differs := func(in, have string) bool { return in != "" && in != have }
	if inlineSecrets || differs(p.Format, provider.Format) || differs(p.BaseURL, provider.BaseURL) ||
		differs(p.UserAgent, provider.UserAgent) || (!isMaskedSecret(p.Proxy) && differs(p.Proxy, provider.Proxy)) {
		return nil, 400, errors.New("connection settings belong to the provider: edit the provider, or omit provider_id to choose one by inline settings")
	}
	p.ProviderID, p.Expected = provider.ID, provider
	p.Format, p.BaseURL, p.Proxy, p.UserAgent = provider.Format, provider.BaseURL, provider.Proxy, provider.UserAgent
	return provider, 0, nil
}

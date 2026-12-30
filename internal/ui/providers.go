package ui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/ui/selectors"
)

type modelCatalogMsg struct {
	catalog api.ModelCatalog
	err     error
}

type providerConfiguredMsg struct {
	initialize api.InitializeResult
	catalog    *api.ModelCatalog
	err        error
}

type providerDeletedMsg struct {
	provider   string
	initialize api.InitializeResult
	err        error
}

func listModelsCmd(ctx context.Context, client api.Client, refresh bool) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return modelCatalogMsg{err: errBackendUnavailable}
		}
		catalog, err := client.ListModels(ctx, api.ListModelsRequest{Refresh: refresh})
		return modelCatalogMsg{catalog: catalog, err: err}
	}
}

func configureProviderCmd(ctx context.Context, client api.Client, request api.ConfigureProviderRequest, openModels bool) tea.Cmd {
	secret := ""
	if request.APIKey != nil {
		secret = *request.APIKey
	}
	return func() tea.Msg {
		if client == nil {
			return providerConfiguredMsg{err: errBackendUnavailable}
		}
		initialized, err := client.ConfigureProvider(ctx, request)
		if err != nil {
			message := err.Error()
			if secret != "" {
				message = strings.ReplaceAll(message, secret, "[redacted]")
			}
			return providerConfiguredMsg{err: errors.New(message)}
		}
		result := providerConfiguredMsg{initialize: initialized}
		if openModels {
			catalog, catalogErr := client.ListModels(ctx, api.ListModelsRequest{})
			result.catalog, result.err = &catalog, catalogErr
		}
		return result
	}
}

func deleteProviderCmd(ctx context.Context, client api.Client, provider string) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return providerDeletedMsg{provider: provider, err: errBackendUnavailable}
		}
		initialized, err := client.DeleteProvider(ctx, api.DeleteProviderRequest{Provider: provider})
		return providerDeletedMsg{provider: provider, initialize: initialized, err: err}
	}
}

const customProviderPrefix = "openai-compatible:"

func (m *Model) openProviderSelector() {
	m.openSurface(surfaceProvider)
	var options []selectors.Option
	for _, provider := range m.providerOptions() {
		note := map[bool]string{true: "configured", false: "needs setup"}[provider.Configured]
		custom := provider.Custom || strings.HasPrefix(provider.ID, customProviderPrefix)
		if provider.ID == customProviderID {
			note, custom = "name, endpoint, API key, and model", false
		}
		options = append(options, selectors.Option{ID: provider.ID, Name: provider.Name, Description: note, Active: provider.ID == m.provider, Editable: custom, Deletable: custom})
	}
	m.setSelector(selectors.NewProviderSelector(options))
}

func (m Model) providerChoice(id string) (api.Provider, bool) {
	for _, provider := range m.providerOptions() {
		if provider.ID == id {
			return provider, true
		}
	}
	base := strings.SplitN(id, ":", 2)[0]
	for _, provider := range m.providers {
		if provider.ID == base {
			provider.ID = id
			provider.Configured = m.credentialReady && id == m.provider
			if id == m.provider {
				provider.Endpoint = m.providerEndpoint
			}
			return provider, true
		}
	}
	return api.Provider{}, false
}

func (m Model) providerOptions() []api.Provider {
	options := append([]api.Provider(nil), m.providers...)
	if strings.HasPrefix(m.provider, customProviderPrefix) {
		found := false
		for _, provider := range options {
			if provider.ID == m.provider {
				found = true
				break
			}
		}
		if !found {
			name := strings.TrimPrefix(m.provider, customProviderPrefix)
			options = append(options, api.Provider{ID: m.provider, Name: name + " (Custom)", Configured: true, Endpoint: m.providerEndpoint, RequiresEndpoint: true})
		}
	}
	for _, provider := range options {
		if provider.ID == customProviderID {
			return options
		}
	}
	return append(options, api.Provider{ID: customProviderID, Name: "Custom OpenAI-compatible", RequiresEndpoint: true})
}

// openModelSelector lists the cached catalog, or reports that it is empty.
func (m *Model) openModelSelector() bool {
	var options []selectors.Option
	warnings := 0
	for _, provider := range m.modelCatalog {
		if provider.MetadataWarning != "" {
			warnings++
		}
		models := append([]api.Model(nil), provider.Models...)
		sort.SliceStable(models, func(i, j int) bool { return models[i].ID < models[j].ID })
		for _, model := range models {
			var notes []string
			if model.ContextLength > 0 {
				notes = append(notes, fmt.Sprintf("%dk", model.ContextLength/1000))
			}
			if provider.MetadataWarning != "" {
				notes = append(notes, "cached")
			}
			options = append(options, selectors.Option{
				ID: model.ID, GroupID: provider.ID, Group: firstNonEmpty(provider.Name, provider.ID, "Models"),
				Name: firstNonEmpty(model.Name, model.ID), Description: strings.Join(notes, " · "),
				Active: provider.ID == m.provider && model.ID == m.modelName,
			})
		}
	}
	if len(options) == 0 {
		return false
	}
	m.openSurface(surfaceModel)
	m.credential, m.catalogBusy, m.catalogNote = nil, false, ""
	if warnings > 0 {
		m.catalogNote = fmt.Sprintf("%d provider refresh warning(s); cached models remain available", warnings)
	}
	m.setSelector(selectors.NewModelSelector(options))
	return true
}

func (m *Model) openCredential(setup *credentialSetup) tea.Cmd {
	m.selector = nil
	m.openSurface(surfaceCredential)
	m.credential = setup
	return setup.focus()
}

func (m Model) selectProvider(id string) (Model, tea.Cmd) {
	if id == customProviderID {
		return m, m.openCredential(newCustomCredentialSetup(m.styles))
	}
	provider, ok := m.providerChoice(id)
	if !ok {
		focus := m.closeSurface()
		m.hint = "Unknown provider " + id + "."
		return m, focus
	}
	if !provider.Configured {
		return m, m.openCredential(newCredentialSetup(provider, m.styles))
	}
	m.selector, m.catalogBusy = nil, true
	return m, configureProviderCmd(m.ctx, m.client, api.ConfigureProviderRequest{Provider: &provider.ID}, false)
}

func (m Model) updateProvider(msg tea.Msg) (Model, tea.Cmd) {
	fail := func(text string) (Model, tea.Cmd) {
		focus := m.closeSurface()
		m.appendEntry(entryError, text)
		return m, focus
	}
	switch msg := msg.(type) {
	case modelCatalogMsg:
		if msg.err != nil {
			return fail("Model refresh failed: " + msg.err.Error())
		}
		if m.surface != surfaceModel {
			return m, nil // dismissed while loading
		}
		m.modelCatalog = msg.catalog.Providers
		if !m.openModelSelector() {
			return fail("No text-generation models are available for the configured providers.")
		}
	case credentialSubmittedMsg:
		return m, configureProviderCmd(m.ctx, m.client, msg.request(), msg.openModels)
	case credentialCancelledMsg:
		return m, m.closeSurface()
	case providerConfiguredMsg:
		if msg.err != nil {
			if m.credential != nil {
				m.credential.loading, m.credential.err = false, msg.err.Error()
				return m, m.credential.focus()
			}
			return fail("Provider configuration failed: " + msg.err.Error())
		}
		m.applyInitialize(msg.initialize)
		focus := m.closeSurface()
		if msg.catalog != nil {
			m.modelCatalog = msg.catalog.Providers
			if m.openModelSelector() {
				return m, nil
			}
		}
		m.appendEntry(entryStatus, "Using "+m.modelLabel()+".")
		return m, focus
	case providerDeletedMsg:
		if msg.err != nil {
			return fail("Failed to delete provider: " + msg.err.Error())
		}
		m.applyInitialize(msg.initialize)
		m.catalogBusy = false
		m.appendEntry(entryStatus, "Deleted custom provider "+strings.TrimPrefix(msg.provider, customProviderPrefix)+".")
		m.openProviderSelector()
	}
	return m, nil
}

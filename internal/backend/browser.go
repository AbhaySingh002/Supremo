package backend

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/browser"
)

// SetBrowser connects the optional web browser.
func (s *Service) SetBrowser(manager *browser.Manager) { s.browser = manager }

// latestTimeout bounds the release lookup, which only decorates the status.
const latestTimeout = 6 * time.Second

func (s *Service) BrowserStatus(ctx context.Context, request api.BrowserStatusRequest) (api.Browser, error) {
	if s.browser == nil {
		return api.Browser{}, nil
	}
	status, progress := s.browser.Status(), s.browser.Progress()
	out := api.Browser{
		Choice: string(status.Choice), WebOff: status.WebOff, Version: status.Version, Installed: status.Path != "", Managed: status.Managed, Supported: s.browser.Supported() == nil,
		Phase: string(progress.Phase), Done: progress.Done, Total: progress.Total,
	}
	if request.CheckLatest && out.Supported {
		ctx, cancel := context.WithTimeout(ctx, latestTimeout)
		defer cancel()
		if release, err := s.browser.Latest(ctx); err == nil {
			out.Latest, out.Size, out.Upgrade = release.Version, release.Size, status.Upgradable(release.Version)
		}
	}
	return out, nil
}

func (s *Service) ConfigureBrowser(ctx context.Context, request api.ConfigureBrowserRequest) (api.Browser, error) {
	if s.browser == nil {
		return api.Browser{}, errors.New("the browser is not available here")
	}
	var err error
	switch request.Action {
	case api.BrowserInstall:
		_, err = s.browser.Setup(ctx)
	case api.BrowserUse:
		err = s.browser.UseInstalled()
	case api.BrowserOff:
		err = s.browser.Decline()
	case api.WebOn, api.WebOff:
		err = s.browser.SetWeb(request.Action == api.WebOn)
	case api.BrowserRemove:
		err = s.browser.Remove()
	default:
		err = fmt.Errorf("unknown browser action %q", request.Action)
	}
	if err != nil {
		return api.Browser{}, err
	}
	return s.BrowserStatus(ctx, api.BrowserStatusRequest{})
}

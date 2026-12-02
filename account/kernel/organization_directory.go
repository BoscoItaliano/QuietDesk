package kernel

import (
	"context"
	"net/http"

	"quietdesk/account/wire"
)

func (k *Kernel) activeTeamSession(epoch *uint64) (session, error) {
	active, err := k.activeSession()
	if err == nil && epoch != nil && *epoch != active.generation {
		return session{}, ErrNotLogged
	}
	return active, err
}

func (k *Kernel) ListOrganizationDirectory(ctx context.Context, req wire.OrganizationListRequest) (wire.OrganizationPage, error) {
	var page wire.OrganizationPage
	active, err := k.activeTeamSession(req.DirectoryEpoch)
	if err != nil {
		return page, err
	}
	req.DirectoryEpoch = nil
	err = k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationListPath, req, &page)
	if err == nil && (req.OrganizationID != "" && (page.Organization == nil || page.Organization.ID != req.OrganizationID) ||
		page.Next != "" && (!wire.ValidUUID(page.Next) || page.Next <= req.After)) {
		err = ErrInternal
	}
	return page, err
}

func (k *Kernel) OrganizationRoutes(ctx context.Context, ref wire.OrganizationDeviceReference) (RoutePlan, error) {
	plan := RoutePlan{Mode: "organization"}
	active, err := k.activeTeamSession(ref.DirectoryEpoch)
	if err != nil {
		return plan, err
	}
	ref.DirectoryEpoch = nil
	var route wire.OrganizationRoute
	if err := k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationRoutePath, ref, &route); err != nil {
		return plan, err
	}
	if !wire.ValidDeviceUUID(route.Device.UUID) || route.Device.UUID == active.identity.UUID || !wire.ValidNID(route.Device.NID) || route.Port == 0 {
		return plan, ErrInternal
	}
	k.mu.Lock()
	prefixes := k.host.LANPrefixes
	k.mu.Unlock()
	if prefixes == nil {
		prefixes = k.localPrefixes()
	}
	plan.Routes = lanRoutes(route.LAN, int(route.Port), prefixes, false)
	if len(plan.Routes) == 0 {
		return plan, noRoute("双方没有共同的可用局域网线路")
	}
	plan.Target = ExchangeTarget{UUID: route.Device.UUID, NID: route.Device.NID, Name: route.Device.Name, Platform: route.Platform}
	return plan, nil
}

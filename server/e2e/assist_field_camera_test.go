package e2e

import (
	"context"
	"os"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/config"
)

func TestAndroidFieldCamera(t *testing.T) {
	ui := os.Getenv("QUIETDESK_FIELD_CAMERA_ANDROID_UI")
	mac := os.Getenv("QUIETDESK_FIELD_CAMERA_MAC_VIEWER")
	if ui == "" || mac == "" {
		t.Skip("isolated Android field camera and Mac viewer fixtures")
	}

	for _, mode := range []string{"denial", "app-permission", "device-permission", "background"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
			defer cancel()
			f, pin := pinnedAccountFixture(t)
			if err := config.Update(ctx, f.db, func(s *config.Settings) error {
				s.TemporaryAssist = true
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			relay, _ := accountIDRelay(t, f)
			const user = "field-camera-fixture"
			if _, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: user, Password: password}); err != nil {
				t.Fatal(err)
			}
			technician := openKernelWithClock(t, "", user, nil)
			if _, err := technician.SetServer(ctx, f.url, pin); err != nil {
				t.Fatal(err)
			}
			if err := technician.LoginPassword(kernel.PasswordLogin{Username: user, Password: password}); err != nil {
				t.Fatal(err)
			}

			waitSnapshotWithin(t, technician.Kernel, 20*time.Second, func(s kernel.Snapshot) bool {
				return s.Phase == kernel.LoggedIn && s.Server.Features.TemporaryAssist
			})

			phone, input, events := startMobileAssistProcess(t, ctx, ui)
			inputData := map[string]string{"url": f.url, "pin": pin, "user": user, "password": password, "mode": mode, "relay": relay}
			var invite string
			if mode == "denial" {
				create, err := kernel.NewAssistInvitation()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := technician.AssistDevice(ctx, create); err != nil {
					t.Fatal(err)
				}
				inputData["code"], invite = create.Code, create.Invite
			}
			if err := input.Encode(inputData); err != nil {
				t.Fatal(err)
			}
			if invite == "" {
				code := readMobileAssistEvent(t, events)
				claim, err := technician.AssistDevice(ctx, wire.AssistRequest{Action: wire.AssistClaim, Code: code})
				if err != nil {
					t.Fatalf("technician claim failed: %v (retry after %ds)", err, kernel.AssistRetryAfter(err))
				}
				invite = claim.Invite
			}
			request := func(action wire.AssistAction) (wire.AssistStatusResponse, error) {
				return technician.AssistDevice(ctx, wire.AssistRequest{Action: action, Invite: invite})
			}
			assertMobileAssistEvent(t, events, "confirm")
			if mode == "denial" || mode == "app-permission" {
				expected := "denied"
				if mode == "app-permission" {
					expected = "permission-denied"
				}
				assertMobileAssistEvent(t, events, expected)
			} else {
				assertMobileAssistEvent(t, events, "approved")
				var answer wire.AssistStatusResponse
				waitIDCondition(t, "approved Android camera invitation", func() bool {
					time.Sleep(500 * time.Millisecond)
					var err error
					answer, err = request(wire.AssistStatus)
					return err == nil && answer.State == wire.AssistApproved
				})
				answer, err := request(wire.AssistHandoff)
				if err != nil || answer.Handoff == nil {
					t.Fatalf("Mac technician handoff missing: %v (retry after %ds)", err, kernel.AssistRetryAfter(err))
				}
				// Give the host its initial registration window before attaching the existing Mac viewer.
				time.Sleep(1500 * time.Millisecond)
				viewer, routeInput, macEvents := startMobileAssistProcess(t, ctx, mac)
				if err := routeInput.Encode(answer.Handoff); err != nil {
					t.Fatal(err)
				}
				assertMobileAssistEvent(t, macEvents, "decoded")
				assertMobileAssistEvent(t, macEvents, "marked")
				assertMobileAssistEvent(t, events, "cleared")
				assertMobileAssistEvent(t, macEvents, "resumed")
				expected := "device-stopped"
				if mode == "background" {
					expected = "background-stopped"
				}
				assertMobileAssistEvent(t, events, expected)
				assertMobileAssistEvent(t, macEvents, "ended")
				if err := viewer.Wait(); err != nil {
					t.Fatal(err)
				}
			}
			waitIDCondition(t, "Android camera invitation closed", func() bool {
				time.Sleep(500 * time.Millisecond)
				reply, err := request(wire.AssistStatus)
				return err == nil && !reply.State.Live() && reply.Handoff == nil
			})
			if err := phone.Wait(); err != nil {
				t.Fatal(err)
			}
			t.Logf("PASS %s: local consent and invitation closed on both sides", mode)
		})
	}
}

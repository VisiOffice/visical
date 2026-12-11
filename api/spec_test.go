package api_test

import (
	"strings"
	"testing"

	"github.com/VisiOffice/visical/api"
)

func TestOpenAPISpecValid(t *testing.T) {
	if err := api.ValidateSpec(); err != nil {
		t.Fatalf("ValidateSpec failed: %v", err)
	}
}

func TestPublicOpenAPIFiltersInternalRoutes(t *testing.T) {
	pub, err := api.PublicOpenAPIYAML()
	if err != nil {
		t.Fatalf("PublicOpenAPIYAML: %v", err)
	}
	s := string(pub)
	for _, hidden := range []string{"/api/v1/auth/login", "/api/v1/auth/mfa", "/api/v1/calendar-webhooks/google"} {
		if strings.Contains(s, hidden) {
			t.Errorf("public OpenAPI spec must omit internal route %q", hidden)
		}
	}
	for _, visible := range []string{"/api/v1/calendars", "/api/v1/events", "/api/v1/bookings", "/api/v1/webhooks"} {
		if !strings.Contains(s, visible) {
			t.Errorf("public OpenAPI spec missing public route %q", visible)
		}
	}
}

func TestOperationsResolveBodyAndQuerySchemas(t *testing.T) {
	ops, err := api.Operations()
	if err != nil {
		t.Fatalf("Operations: %v", err)
	}
	var foundCreateBooking, foundListEvents bool
	for _, op := range ops {
		if op.OperationID == "create_booking" {
			foundCreateBooking = true
			props, _ := op.RequestBodySchema["properties"].(map[string]any)
			if props == nil || props["event_type_id"] == nil || props["invitee_email"] == nil {
				t.Fatalf("expected resolved requestBody schema for create_booking, got %+v", op.RequestBodySchema)
			}
		}
		if op.OperationID == "list_events" {
			foundListEvents = true
			if len(op.QueryParams) < 3 {
				t.Fatalf("expected typed query params on list_events, got %+v", op.QueryParams)
			}
		}
	}
	if !foundCreateBooking || !foundListEvents {
		t.Fatalf("expected create_booking and list_events in operations")
	}
}

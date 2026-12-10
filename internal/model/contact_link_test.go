package model

import (
	"maps"
	"testing"

	"github.com/google/uuid"
)

func TestPlanContactLinkTransfer(t *testing.T) {
	source := &Contact{
		Phone:    "+380501112233",
		Metadata: map[string]string{"a": "1", "guest.b": "2", "c": "3", ".phone_number": "+380501112233"},
		Via:      []*ViaCommunication{{Via: "web"}, {Via: "telegram"}, nil},
	}
	target := &Contact{
		BaseModel: BaseModel{ID: uuid.New()},
		Metadata:  map[string]string{"guest.c": "target"},
		Via:       []*ViaCommunication{{Via: "web"}},
	}

	transfer := PlanContactLinkTransfer(source, target)

	if transfer.Phone != "+380501112233" {
		t.Fatalf("phone = %q", transfer.Phone)
	}

	if want := map[string]string{"guest.a": "1", "guest.b": "2", "guest.phone_number": "+380501112233"}; !maps.Equal(transfer.Metadata, want) {
		t.Fatalf("metadata = %v, want %v", transfer.Metadata, want)
	}

	if len(transfer.Via) != 1 || transfer.Via[0].Via != "telegram" || transfer.Via[0].ContactID != target.ID {
		t.Fatalf("via = %+v", transfer.Via)
	}

	target.Phone = "+380661112233"
	if PlanContactLinkTransfer(source, target).Phone != "" {
		t.Fatal("target phone must win")
	}

	if !PlanContactLinkTransfer(&Contact{}, &Contact{}).IsEmpty() {
		t.Fatal("empty guest must transfer nothing")
	}

	if audit := (&ContactLinkTransfer{}).Audit(); len(audit) != 0 {
		t.Fatalf("empty audit = %v", audit)
	}
}

func TestGuestMetadataKey(t *testing.T) {
	for in, want := range map[string]string{
		"a":             "guest.a",
		".phone_number": "guest.phone_number",
		"..x":           "guest..x",
		"guest.b":       "guest.b",
	} {
		if got := GuestMetadataKey(in); got != want {
			t.Errorf("GuestMetadataKey(%q) = %q, want %q", in, got, want)
		}
	}
}

package test

import (
	"test/freeRanUe"
	"test/pinger"
	"testing"
)

// The rating group tests run in two phases around a core network restart that
// keeps MongoDB (see ci-test-e2e-basic.sh, TestRatingGroupCoreRestart).
//
// PCF allocates rating groups from an in-memory generator, which starts over
// after a restart, while the per-session charging copies it writes to MongoDB
// persist. The first phase leaves such copies behind; the second checks that a
// new PDU session still gets charging, i.e. PCF does not reuse a rating group
// that a persisted copy owns.

var testRatingGroupCases = []struct {
	name        string
	destination string
}{
	{
		name:        "session level ping 8.8.8.8",
		destination: EIGHT_IP,
	},
	{
		name:        "flow level ping 1.1.1.1",
		destination: ONE_IP,
	},
}

func pingRatingGroupCases(t *testing.T) {
	for _, testCase := range testRatingGroupCases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := pinger.Pinger(testCase.destination, NIC_1); err != nil {
				t.Errorf("Ping %s failed: expected ping success, but got %v", testCase.destination, err)
			}
		})
	}
}

// TestRatingGroupBeforeRestart establishes a charged PDU session and exits
// without deregistering, so the session and its charging copies stay in the
// core network when it is restarted.
func TestRatingGroupBeforeRestart(t *testing.T) {
	fru, err := freeRanUe.NewFreeRanUe()
	if err != nil {
		t.Fatalf("Failed to create FreeRanUe: %v", err)
	}
	// No Deactivate: it deregisters the UE, which releases the session and
	// deletes its charging copies.
	if err := fru.Activate(); err != nil {
		t.Fatalf("Failed to activate FreeRanUe: %v", err)
	}

	pingRatingGroupCases(t)
}

// TestRatingGroupAfterRestart establishes a charged PDU session after the core
// network restart, while the charging copies of the first phase remain.
func TestRatingGroupAfterRestart(t *testing.T) {
	fru, err := freeRanUe.NewFreeRanUe()
	if err != nil {
		t.Fatalf("Failed to create FreeRanUe: %v", err)
	}
	if err := fru.Activate(); err != nil {
		t.Fatalf("Failed to activate FreeRanUe: %v", err)
	}
	defer func() {
		if err := fru.Deactivate(); err != nil {
			t.Errorf("Failed to deactivate FreeRanUe: %v", err)
		}
	}()

	pingRatingGroupCases(t)
}

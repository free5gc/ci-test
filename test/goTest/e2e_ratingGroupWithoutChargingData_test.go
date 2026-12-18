package test

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"test/freeRanUe"
)

// A rating group whose charging data is missing must not affect the other
// rating groups of the session (free5gc/free5gc#1248).
//
// The subscriber has a session-level online rule (8.8.8.8) and a flow-level
// online rule for 1.1.1.1/32, each with its own rating group. Once the PDU
// session is up, the session charging copy of the 1.1.1.1/32 rating group is
// deleted, so CHF has no charging data for it. CHF refuses that rating group
// and grants the other one: 1.1.1.1 gets no reply, 8.8.8.8 keeps answering.
// 1.1.1.1 is blocked because SMF asks for the rating group's quota at its
// first usage and the UPF holds an online flow until a quota arrives.
//
// The UE then deregisters, and PCF must delete the session charging copies,
// i.e. the PDU session is released on PCF's side. The status of CHF's answer
// to the charging release is not checked here.

const (
	MONGO_URI            = "mongodb://db:27017"
	MONGO_DB             = "free5gc"
	CHARGING_DATA_COLL   = "policyData.ues.chargingData"
	UNFUNDED_FLOW_FILTER = ONE_IP + "/32"

	PING_COUNT   = 40
	PING_TIMEOUT = 30 * time.Second
	// The first reply or two is lost while the first usage report is
	// answered, and a CI runner may lose a few more on the way to 8.8.8.8.
	// A stall of the session's charging loses far more: 12 for a 3 s stall,
	// all 40 before free5gc/chf#81.
	FUNDED_MAX_LOST = 8

	RELEASE_TIMEOUT = 10 * time.Second
)

var (
	pingReceivedRegexp = regexp.MustCompile(`(\d+) received`)
	pingErrorsRegexp   = regexp.MustCompile(`\+(\d+) errors`)
)

func TestRatingGroupWithoutChargingData(t *testing.T) {
	fru, err := freeRanUe.NewFreeRanUe()
	if err != nil {
		t.Fatalf("Failed to create FreeRanUe: %v", err)
	}
	if err := fru.Activate(); err != nil {
		t.Fatalf("Failed to activate FreeRanUe: %v", err)
	}
	defer func() {
		// No-op once deactivated below.
		if err := fru.Deactivate(); err != nil {
			t.Errorf("Failed to deactivate FreeRanUe: %v", err)
		}
	}()

	if err := deleteSessionChargingCopy(UE_IMSI, UNFUNDED_FLOW_FILTER); err != nil {
		t.Fatalf("Failed to delete the charging data of %s: %v", UNFUNDED_FLOW_FILTER, err)
	}

	// Ping both destinations at the same time, so the funded flow is checked
	// while CHF refuses the other rating group.
	var funded, unfunded int
	var fundedErr, unfundedErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		funded, fundedErr = pingReceived(EIGHT_IP, NIC_1, PING_COUNT)
	}()
	go func() {
		defer wg.Done()
		unfunded, unfundedErr = pingReceived(ONE_IP, NIC_1, PING_COUNT)
	}()
	wg.Wait()
	t.Logf("Ping %s: %d of %d replies, ping %s: %d of %d replies",
		EIGHT_IP, funded, PING_COUNT, ONE_IP, unfunded, PING_COUNT)

	t.Run("funded rating group keeps its traffic", func(t *testing.T) {
		if fundedErr != nil {
			t.Fatalf("Ping %s failed: %v", EIGHT_IP, fundedErr)
		}
		if funded < PING_COUNT-FUNDED_MAX_LOST {
			t.Errorf("Ping %s: expected at least %d of %d replies, got %d",
				EIGHT_IP, PING_COUNT-FUNDED_MAX_LOST, PING_COUNT, funded)
		}
	})

	t.Run("rating group without charging data is blocked", func(t *testing.T) {
		if unfundedErr != nil {
			t.Fatalf("Ping %s failed: %v", ONE_IP, unfundedErr)
		}
		if unfunded != 0 {
			t.Errorf("Ping %s: expected no reply, got %d of %d", ONE_IP, unfunded, PING_COUNT)
		}
	})

	t.Run("PDU session is released", func(t *testing.T) {
		// The session-level copy must still be there, or its absence below
		// would prove nothing.
		before, err := countSessionChargingCopies(UE_IMSI)
		if err != nil {
			t.Fatalf("Failed to read the session charging copies: %v", err)
		}
		if before != 1 {
			t.Fatalf("Expected 1 session charging copy before the release, found %d", before)
		}

		// Deactivate deregisters the UE, which releases the PDU session; PCF
		// then deletes the session charging copies.
		start := time.Now()
		if err := fru.Deactivate(); err != nil {
			t.Fatalf("Failed to deactivate FreeRanUe: %v", err)
		}
		left, err := waitForSessionChargingCopies(UE_IMSI, RELEASE_TIMEOUT)
		if err != nil {
			t.Fatalf("Failed to read the session charging copies: %v", err)
		}
		if left != 0 {
			t.Errorf("Expected no session charging copy %v after the release, found %d", RELEASE_TIMEOUT, left)
			return
		}
		t.Logf("Session charging copies deleted %v after deregistration started", time.Since(start).Round(10*time.Millisecond))
	})
}

func chargingDataCollection(ctx context.Context) (*mongo.Collection, func(), error) {
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(MONGO_URI))
	if err != nil {
		return nil, nil, err
	}
	disconnect := func() {
		_ = client.Disconnect(context.Background())
	}
	return client.Database(MONGO_DB).Collection(CHARGING_DATA_COLL), disconnect, nil
}

// deleteSessionChargingCopy deletes the per-session charging copy that PCF
// wrote for the flow, i.e. the document of that flow that carries a rating
// group. The subscriber's own charging data, without a rating group, is kept.
func deleteSessionChargingCopy(ueId, filter string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	coll, disconnect, err := chargingDataCollection(ctx)
	if err != nil {
		return err
	}
	defer disconnect()

	result, err := coll.DeleteMany(ctx, bson.M{
		"ueId":        ueId,
		"filter":      filter,
		"ratingGroup": bson.M{"$ne": nil},
	})
	if err != nil {
		return err
	}
	if result.DeletedCount != 1 {
		return fmt.Errorf("expected to delete 1 session charging copy, deleted %d", result.DeletedCount)
	}
	return nil
}

func countSessionChargingCopies(ueId string) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	coll, disconnect, err := chargingDataCollection(ctx)
	if err != nil {
		return 0, err
	}
	defer disconnect()

	return coll.CountDocuments(ctx, bson.M{"ueId": ueId, "ratingGroup": bson.M{"$ne": nil}})
}

// waitForSessionChargingCopies waits up to timeout for the subscriber's
// session charging copies to be deleted and returns how many are left.
func waitForSessionChargingCopies(ueId string, timeout time.Duration) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout+5*time.Second)
	defer cancel()

	coll, disconnect, err := chargingDataCollection(ctx)
	if err != nil {
		return 0, err
	}
	defer disconnect()

	deadline := time.Now().Add(timeout)
	for {
		left, err := coll.CountDocuments(ctx, bson.M{"ueId": ueId, "ratingGroup": bson.M{"$ne": nil}})
		if err != nil || left == 0 || time.Now().After(deadline) {
			return left, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// pingReceived sends count pings at 250 ms intervals and returns the number of
// replies. No reply is a result here, not an error, but an ICMP error such as
// an unreachable destination is: a dropped packet gets no answer at all.
func pingReceived(dstIP, nic string, count int) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), PING_TIMEOUT)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ping", "-I", nic, "-i", "0.25", "-W", "1", "-c", strconv.Itoa(count), dstIP)
	output, _ := cmd.CombinedOutput()

	if match := pingErrorsRegexp.FindSubmatch(output); match != nil {
		return 0, fmt.Errorf("%s errors: %s", match[1], output)
	}
	match := pingReceivedRegexp.FindSubmatch(output)
	if match == nil {
		return 0, fmt.Errorf("no ping summary in output: %s", output)
	}
	return strconv.Atoi(string(match[1]))
}

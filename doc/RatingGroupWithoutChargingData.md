# Rating Group Without Charging Data

## Topology

```test
ci - gnb - upf
```

## Test Command

```bash
./ci-test-e2e-basic.sh -t TestRatingGroupWithoutChargingData
```

## Test File

- [e2e_ratingGroupWithoutChargingData_test.go](../test/goTest/e2e_ratingGroupWithoutChargingData_test.go)
- [test-e2e-rating-group-without-charging-data.sh](../test/test-e2e-rating-group-without-charging-data.sh)

## Background

A PDU session with online charging can carry several rating groups. When CHF has no charging data for one of them, it refuses that rating group at once and keeps granting the others ([free5gc/free5gc#1248](https://github.com/free5gc/free5gc/issues/1248)). The traffic of the refused rating group is blocked; the traffic of the others continues. Before the fix ([free5gc/chf#81](https://github.com/free5gc/chf/pull/81)), CHF waited 5 s for each such request and the session's other charging requests waited behind it, so the funded traffic stopped too.

The test removes a rating group's charging data by deleting the session copy that PCF wrote to MongoDB for the 1.1.1.1/32 flow, after the PDU session is established. That copy holds both the rating group's tariff and its balance, so CHF refuses the rating group as unrated. 1.1.1.1 is blocked from its first packet because SMF asks for the rating group's quota at its first usage, and the UPF holds an online flow until a quota arrives.

## Test Cases

1. UE registration, PDU session with session level and flow level online charging
2. Delete the session charging copy of the flow level rating group (1.1.1.1/32)
3. Ping 8.8.8.8 and 1.1.1.1 at the same time, 40 pings each at 250 ms intervals
   - 8.8.8.8 (session level, funded): at least 32 replies (the first reply or two is lost while the first usage report is answered, and the path to 8.8.8.8 may lose a few)
   - 1.1.1.1 (flow level, no charging data): no reply and no ICMP error
4. Deregistration: PCF deletes the UE's session charging copies within 10 s

The status of CHF's answer to the charging release is not checked.

## Test Steps

1. Post ue subscription data to db via web console's api
2. Activate free-ue, delete the session charging copy, and run the ping cases
3. Check that the session level charging copy is still there, deactivate free-ue, and check that no session charging copy of the UE remains in MongoDB
4. Delete ue subscription data from db via web console's api

# Rating Group Core Restart

## Topology

```test
ci - gnb - upf
```

## Test Command

```bash
./ci-test-e2e-basic.sh -t TestRatingGroupCoreRestart
```

## Test File

- [e2e_ratingGroup_test.go](../test/goTest/e2e_ratingGroup_test.go)
- [test-e2e-rating-group.sh](../test/test-e2e-rating-group.sh)

## Background

For each charged PDU session, PCF allocates a rating group and writes a session copy of the charging data, keyed by `ueId` and `ratingGroup`, to MongoDB. CHF looks the copy up by the same key.

The rating group allocator lives in PCF's memory and starts over when PCF restarts, but the copies persist: a core network stopped without releasing its sessions leaves them behind. PCF must not hand out a rating group that such a copy still owns, otherwise the new session's charging data collides with it and the PDU session establishment is rejected.

## Test Cases

1. Before restart: UE registration, PDU session with session and flow level charging
   - Ping 8.8.8.8 (session level charging)
   - Ping 1.1.1.1 (flow level charging)
2. Check that session charging copies remain in MongoDB
3. After restart: UE registration, PDU session with session and flow level charging
   - Ping 8.8.8.8 (session level charging)
   - Ping 1.1.1.1 (flow level charging)

## Test Steps

1. Post ue subscription data to db via web console's api
2. Activate free-ue, run the before restart test cases, and exit without deregistration, so the session and its charging copies stay
3. Check the charging copies in MongoDB: the test fails if none remains, since it would prove nothing
4. Restart every service but MongoDB
5. Activate free-ue, run the after restart test cases, and deactivate free-ue
6. Delete ue subscription data from db via web console's api

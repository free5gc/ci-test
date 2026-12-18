#!/bin/bash

##########################
#
# usage:
# ./ci-test-e2e-basic.sh -t <test-name> <-b> <-l [datetime]>
#
# e.g. ./ci-test-e2e-basic.sh -t TestRegPduCharging <-b> <-l>
#      ./ci-test-e2e-basic.sh -t TestRatingGroupCoreRestart <-b> <-l>
#      ./ci-test-e2e-basic.sh -t TestRatingGroupWithoutChargingData <-b> <-l>
#
# -b, --build          : use the build compose file
# -l, --log [datetime] : save docker compose logs to log/<datetime>/e2e-basic/<test-name>/
#                        (datetime defaults to now, format YYYYMMDD-HHMMSS)
#
##########################

TEST_POOL="TestRegPduCharging|TestRatingGroupCoreRestart|TestRatingGroupWithoutChargingData"

COMPOSE_FILE="composes/build/docker-compose-e2e-basic.yaml"
CI_COMPOSE_FILE="composes/docker-compose-ci-e2e-basic.yaml"

TIMEOUT=1800 # 30 minutes
CI_TIMEOUT=300 # 5 minutes

TARGET_COMPOSE_FILE="$CI_COMPOSE_FILE"
TARGET_TIMEOUT="$CI_TIMEOUT"
TARGET_TEST=""

SAVE_LOG=false
RUN_DATETIME=""

while [[ $# -gt 0 ]]; do
    case "$1" in
        -b|--build)
            TARGET_COMPOSE_FILE="$COMPOSE_FILE"
            TARGET_TIMEOUT="$TIMEOUT"
            shift
            ;;
        -t|--test)
            TARGET_TEST="$2"
            shift 2
            ;;
        -l|--log)
            SAVE_LOG=true
            # optional datetime, so a batch of runs can share one log folder
            if [[ -n "$2" && "$2" != -* ]]; then
                RUN_DATETIME="$2"
                shift
            fi
            shift
            ;;
        *)
            break
            ;;
    esac
done

# check if the test name is in the allowed test pool
if [[ ! "$TARGET_TEST" =~ ^($TEST_POOL)$ ]]; then
    echo "Error: test name '$TARGET_TEST' is not in the allowed test pool"
    echo "Allowed tests: $TEST_POOL"
    exit 1
fi

RUN_DATETIME="${RUN_DATETIME:-$(date +%Y%m%d-%H%M%S)}"
LOG_DIR="log/$RUN_DATETIME/e2e-basic/$TARGET_TEST"

# save docker compose logs (all + per service) into $LOG_DIR when -l is given
# print the rating groups that own a session charging copy in MongoDB, e.g. [1,2]
charging_rating_groups() {
    docker compose -f "$TARGET_COMPOSE_FILE" exec -T db mongo free5gc --quiet --eval \
        'print(JSON.stringify(db.policyData.ues.chargingData.distinct("ratingGroup", {ratingGroup: {$ne: null}}).sort()))'
}

# restart every service but MongoDB, so the core network comes back with the same data
restart_core_network() {
    local services
    services=$(docker compose -f "$TARGET_COMPOSE_FILE" config --services | grep -vx db)
    docker compose -f "$TARGET_COMPOSE_FILE" stop $services || return 1
    docker compose -f "$TARGET_COMPOSE_FILE" up -d --wait --wait-timeout "$TARGET_TIMEOUT" || return 1
    sleep 5
}

save_logs() {
    [ "$SAVE_LOG" = true ] || return 0
    mkdir -p "$LOG_DIR"
    docker compose -f "$TARGET_COMPOSE_FILE" logs --no-color -t > "$LOG_DIR/all.log" 2>&1
    for svc in $(docker compose -f "$TARGET_COMPOSE_FILE" config --services); do
        docker compose -f "$TARGET_COMPOSE_FILE" logs --no-color -t "$svc" > "$LOG_DIR/$svc.log" 2>&1
    done
    echo "Docker compose logs saved to $LOG_DIR"
}

# force-cleanup any leftovers from a previous run that failed to tear down cleanly
docker compose -f "$TARGET_COMPOSE_FILE" down --remove-orphans -v || true
docker rm -f mongodb ci-mongodb 2>/dev/null || true

# Up the containers using the selected compose file
if ! docker compose -f "$TARGET_COMPOSE_FILE" up -d --wait --wait-timeout "$TARGET_TIMEOUT"; then
    echo "Error: Failed to start containers using $TARGET_COMPOSE_FILE"
    docker compose -f "$TARGET_COMPOSE_FILE" logs
    save_logs
    docker compose -f "$TARGET_COMPOSE_FILE" down --remove-orphans -v || true
    exit 1
fi

sleep 5

# run test
echo "Running test... $TARGET_TEST"

case "$TARGET_TEST" in
    "TestRegPduCharging")
        docker exec ue /bin/bash -c "cd test && ./test-e2e-reg-pdu-charging.sh"
        exit_code=$?
    ;;
    "TestRatingGroupCoreRestart")
        # PCF restarts its rating group allocator, but the session charging
        # copies left in MongoDB must keep their rating groups to themselves.
        docker exec ue /bin/bash -c "cd test && ./test-e2e-rating-group.sh before"
        exit_code=$?

        if [ $exit_code -eq 0 ]; then
            stale_groups=$(charging_rating_groups)
            echo "Rating groups owned before restart: $stale_groups"
            if [ -z "$stale_groups" ] || [ "$stale_groups" = "[]" ]; then
                echo "Error: no session charging copy left before restart, the test would prove nothing"
                exit_code=1
            fi
        fi

        if [ $exit_code -eq 0 ]; then
            echo "Restarting core network (MongoDB kept)..."
            if ! restart_core_network; then
                echo "Error: Failed to restart core network"
                exit_code=1
            fi
        fi

        if [ $exit_code -eq 0 ]; then
            docker exec ue /bin/bash -c "cd test && ./test-e2e-rating-group.sh after"
            exit_code=$?
            echo "Rating groups owned after restart: $(charging_rating_groups)"
        fi
    ;;
    "TestRatingGroupWithoutChargingData")
        docker exec ue /bin/bash -c "cd test && ./test-e2e-rating-group-without-charging-data.sh"
        exit_code=$?
    ;;
esac

if [ $exit_code -ne 0 ]; then
    docker compose -f "$TARGET_COMPOSE_FILE" logs
fi

save_logs

# Cleanup: Stop and remove the containers after the test
if ! docker compose -f "$TARGET_COMPOSE_FILE" down --remove-orphans -v; then
    echo "Warning: Failed to stop and remove containers using $TARGET_COMPOSE_FILE, forcing cleanup"
    docker compose -f "$TARGET_COMPOSE_FILE" rm -f -s -v || true
fi

echo "Test completed with exit code: $exit_code"

exit $exit_code
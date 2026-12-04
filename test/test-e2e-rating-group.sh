#!/bin/bash

##########################
#
# usage:
# ./test-e2e-rating-group.sh <before | after>
#
# e.g. ./test-e2e-rating-group.sh before
#
# before: post the subscriber and leave a charged PDU session in the core network
# after : (after the core network restart) establish a charged PDU session again,
#         then delete the subscriber
#
##########################

SUBSCRIPTION_DATA="json/webconsole-subscription-data-reg-pdu-charging-offline.json"

case "$1" in
    "before")
        echo "test rating group: before core network restart"

        # post ue (ci-test free-ran-ue) data to db
        ./api-webconsole-subscribtion-data-action.sh post "$SUBSCRIPTION_DATA"
        if [ $? -ne 0 ]; then
            echo "Failed to post subscription data"
            exit 1
        fi

        cd goTest
        go test -v -vet=off -run '^TestRatingGroupBeforeRestart$'
        exit $?
    ;;
    "after")
        echo "test rating group: after core network restart"

        cd goTest
        go test -v -vet=off -run '^TestRatingGroupAfterRestart$'
        go_test_exit_code=$?
        cd ..

        # delete ue (ci-test free-ran-ue) data from db
        ./api-webconsole-subscribtion-data-action.sh delete "$SUBSCRIPTION_DATA"
        if [ $? -ne 0 ]; then
            echo "Failed to delete subscription data"
            exit 1
        fi

        exit $go_test_exit_code
    ;;
    *)
        echo "usage: $0 <before | after>"
        exit 1
    ;;
esac

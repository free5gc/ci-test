#!/bin/bash

##########################
#
# usage:
# ./test-e2e-rating-group-without-charging-data.sh
#
# e.g. ./test-e2e-rating-group-without-charging-data.sh
#
##########################

SUBSCRIPTION_DATA="json/webconsole-subscription-data-reg-pdu-charging-online.json"

echo "test rating group without charging data"

# post ue (ci-test free-ran-ue) data to db
./api-webconsole-subscribtion-data-action.sh post "$SUBSCRIPTION_DATA"
if [ $? -ne 0 ]; then
    echo "Failed to post subscription data"
    exit 1
fi

# run test
cd goTest
go test -v -vet=off -run '^TestRatingGroupWithoutChargingData$'
go_test_exit_code=$?
cd ..

# delete ue (ci-test free-ran-ue) data from db
./api-webconsole-subscribtion-data-action.sh delete "$SUBSCRIPTION_DATA"
if [ $? -ne 0 ]; then
    echo "Failed to delete subscription data"
    exit 1
fi

# return the test exit code
exit $go_test_exit_code

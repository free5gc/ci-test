package test

import (
	"testing"
	"time"

	nasIE "github.com/free5gc/nas/ie"
	nasMessage "github.com/free5gc/nas/message"
	ngapMessage "github.com/free5gc/ngap/message"
	"github.com/free5gc/openapi/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDynamicDC(t *testing.T) {
	var (
		n       int
		sendMsg []byte
		recvMsg = make([]byte, 2048)
		err     error
	)

	// Master RAN connect to AMF
	mranConn, err := connectToAmf(AMF_IP, IT_IP, AMF_PORT, IT_N2_PORT)
	require.Nil(t, err, "Master RAN connect to AMF failed: %+v", err)
	defer mranConn.Close()

	// Secondary RAN connect to AMF
	sranConn, err := connectToAmf(AMF_IP, IT_IP, AMF_PORT, IT_N2_PORT_2)
	require.Nil(t, err, "Secondary RAN connect to AMF failed: %+v", err)
	defer sranConn.Close()

	// Master RAN connect to UPF. Uses the standard GTP-U port 2152 on both ends, since
	// UPF always sends downlink replies there (not to an arbitrary local port).
	mupfConn, err := connectToUpf(IT_IP, UPF_IP, IT_N3_PORT, UPF_PORT)
	require.Nil(t, err, "Master RAN connect to UPF failed: %+v", err)
	defer mupfConn.Close()

	// Secondary RAN connect to UPF, via its own IP alias (IT_IP_2) so it can also bind
	// the standard port 2152 without conflicting with the master RAN's socket above.
	supfConn, err := connectToUpf(IT_IP_2, UPF_IP, IT_N3_PORT_2, UPF_PORT)
	require.Nil(t, err, "Secondary RAN connect to UPF failed: %+v", err)
	defer supfConn.Close()

	// Master RAN send NGSetupRequest
	sendMsg, err = GetNGSetupRequest([]byte(IT_GNB_ID), 24, "MasterRAN")
	assert.Nil(t, err)
	_, err = mranConn.Write(sendMsg)
	assert.Nil(t, err)

	// Master RAN receive NGSetupResponse
	n, err = mranConn.Read(recvMsg)
	assert.Nil(t, err)
	ngapPdu, err := ngapMessage.Parse(recvMsg[:n])
	assert.Nil(t, err)
	assert.True(t, ngapPdu.MessageType() == ngapMessage.MessageTypeSuccessfulOutcome &&
		ngapPdu.ProcedureCode() == ngapMessage.ProcedureCodeNGSetup,
		"No NGSetupResponse received from Master RAN.")

	// Secondary RAN send NGSetupRequest
	sendMsg, err = GetNGSetupRequest([]byte(IT_GNB_ID_2), 24, "SecondaryRAN")
	assert.Nil(t, err)
	_, err = sranConn.Write(sendMsg)
	assert.Nil(t, err)

	// Secondary RAN receive NGSetupResponse
	n, err = sranConn.Read(recvMsg)
	assert.Nil(t, err)
	ngapPdu, err = ngapMessage.Parse(recvMsg[:n])
	assert.Nil(t, err)
	assert.True(t, ngapPdu.MessageType() == ngapMessage.MessageTypeSuccessfulOutcome &&
		ngapPdu.ProcedureCode() == ngapMessage.ProcedureCodeNGSetup,
		"No NGSetupResponse received from Secondary RAN.")

	// New UE and initial registration via Master RAN
	ue := NewRanUeContext(UE_IMSI, 1, nasMessage.AlgCiphering128NEA0, nasMessage.AlgIntegrity128NIA2, models.AccessType_3_GPP_ACCESS)
	ue.AmfUeNgapId = 1
	ue.AuthenticationSubs = GetAuthSubscription(UE_K, UE_OPC, "")

	mobileIdentity5GS := MobileIdentity5GS(
		[]uint8{0x01, 0x02, 0xf8, 0x39, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10})
	ueSecurityCapability := ue.GetUESecurityCapability()
	registrationRequest := GetRegistrationRequest(
		nasIE.RegType_InitialReg, mobileIdentity5GS, nil, ueSecurityCapability, nil, nil, nil)
	sendMsg, err = GetInitialUEMessage(ue.RanUeNgapId, registrationRequest, "")
	assert.Nil(t, err)
	_, err = mranConn.Write(sendMsg)
	assert.Nil(t, err)

	// receive NAS Authentication Request
	n, err = mranConn.Read(recvMsg)
	assert.Nil(t, err)
	ngapPdu, err = ngapMessage.Parse(recvMsg[:n])
	assert.Nil(t, err)
	require.True(t, ngapPdu.MessageType() == ngapMessage.MessageTypeInitiatingMessage &&
		ngapPdu.ProcedureCode() == ngapMessage.ProcedureCodeDownlinkNASTransport,
		"No NAS Authentication Request received.")

	nasPdu := GetNasPdu(ue, ngapPdu.(*ngapMessage.DownlinkNASTransport))
	require.NotNil(t, nasPdu)
	require.Equal(t, nasMessage.MsgTypeAuthReq, nasPdu.MsgType(),
		"Received wrong GMM message. Expected Authentication Request.")
	rand := nasPdu.(*nasMessage.AuthReq).AuthParamRAND5GAuthChlg.Rand
	resStat := ue.DeriveRESstarAndSetKey(ue.AuthenticationSubs, rand[:], "5G:mnc093.mcc208.3gppnetwork.org")

	// send NAS Authentication Response
	pdu := GetAuthenticationResponse(resStat, "")
	sendMsg, err = GetUplinkNASTransport(ue.AmfUeNgapId, ue.RanUeNgapId, pdu)
	assert.Nil(t, err)
	_, err = mranConn.Write(sendMsg)
	assert.Nil(t, err)

	// receive NAS Security Mode Command
	n, err = mranConn.Read(recvMsg)
	assert.Nil(t, err)
	ngapPdu, err = ngapMessage.Parse(recvMsg[:n])
	assert.Nil(t, err)
	require.NotNil(t, ngapPdu)
	nasPdu = GetNasPdu(ue, ngapPdu.(*ngapMessage.DownlinkNASTransport))
	require.NotNil(t, nasPdu)
	require.Equal(t, nasMessage.MsgTypeSecModeCmd, nasPdu.MsgType(),
		"Received wrong GMM message. Expected Security Mode Command.")

	// send NAS Security Mode Complete
	registrationRequestWith5GMM := GetRegistrationRequest(nasIE.RegType_InitialReg,
		mobileIdentity5GS, nil, ueSecurityCapability, ue.Get5GMMCapability(), nil, nil)
	pdu = GetSecurityModeComplete(registrationRequestWith5GMM)
	pdu, err = EncodeNasPduWithSecurity(ue, pdu, nasMessage.SecHdrTypeIntegrityProtectedAndCipheredWithNew5gNasSecCtx, true, true)
	assert.Nil(t, err)
	sendMsg, err = GetUplinkNASTransport(ue.AmfUeNgapId, ue.RanUeNgapId, pdu)
	assert.Nil(t, err)
	_, err = mranConn.Write(sendMsg)
	assert.Nil(t, err)

	// receive ngap Initial Context Setup Request
	n, err = mranConn.Read(recvMsg)
	assert.Nil(t, err)
	ngapPdu, err = ngapMessage.Parse(recvMsg[:n])
	assert.Nil(t, err)
	require.True(t, ngapPdu.MessageType() == ngapMessage.MessageTypeInitiatingMessage &&
		ngapPdu.ProcedureCode() == ngapMessage.ProcedureCodeInitialContextSetup,
		"No InitialContextSetup received.")

	// send ngap Initial Context Setup Response
	sendMsg, err = GetInitialContextSetupResponse(ue.AmfUeNgapId, ue.RanUeNgapId)
	assert.Nil(t, err)
	_, err = mranConn.Write(sendMsg)
	assert.Nil(t, err)

	// send NAS Registration Complete
	pdu = GetRegistrationComplete(nil)
	pdu, err = EncodeNasPduWithSecurity(ue, pdu, nasMessage.SecHdrTypeIntegrityProtectedAndCiphered, true, false)
	assert.Nil(t, err)
	sendMsg, err = GetUplinkNASTransport(ue.AmfUeNgapId, ue.RanUeNgapId, pdu)
	assert.Nil(t, err)
	_, err = mranConn.Write(sendMsg)
	assert.Nil(t, err)

	// receive UE Configuration Update Command (equivalent to recvUeConfigUpdateCmd in reference test)
	n, err = mranConn.Read(recvMsg)
	assert.Nil(t, err)
	ngapPdu, err = ngapMessage.Parse(recvMsg[:n])
	assert.Nil(t, err)
	assert.Equal(t, ngapMessage.MessageTypeInitiatingMessage, ngapPdu.MessageType(), "Not MessageTypeInitiatingMessage")
	assert.Equal(t, ngapMessage.ProcedureCodeDownlinkNASTransport, ngapPdu.ProcedureCode(), "Not ProcedureCodeDownlinkNASTransport")

	time.Sleep(100 * time.Millisecond)

	// ============================================
	// PDU Session Establishment WITHOUT DC: only the master RAN gets a QoS flow
	// mapping at this point. Dual connectivity is added later via a PDU Session
	// Resource Modify Indication, not at establishment.
	// ============================================
	sNssai := models.Snssai{
		Sst: SST,
		Sd:  SD,
	}
	pdu = GetUlNasTransport_PduSessionEstablishmentRequest(10, nasIE.ReqType_InitialReq, "internet", &sNssai)
	pdu, err = EncodeNasPduWithSecurity(ue, pdu, nasMessage.SecHdrTypeIntegrityProtectedAndCiphered, true, false)
	assert.Nil(t, err)
	sendMsg, err = GetUplinkNASTransport(ue.AmfUeNgapId, ue.RanUeNgapId, pdu)
	assert.Nil(t, err)
	_, err = mranConn.Write(sendMsg)
	assert.Nil(t, err)

	// receive ngap PDU Session Resource Setup Request
	n, err = mranConn.Read(recvMsg)
	assert.Nil(t, err)
	ngapPdu, err = ngapMessage.Parse(recvMsg[:n])
	assert.Nil(t, err)
	require.True(t, ngapPdu.MessageType() == ngapMessage.MessageTypeInitiatingMessage &&
		ngapPdu.ProcedureCode() == ngapMessage.ProcedureCodePDUSessionResourceSetup,
		"No PDU Session Resource Setup Request received.")

	// The UPF ends of the N3 tunnels: the UL NG-U UP TNL Information for the master
	// RAN, the Additional UL NG-U UP TNL Information for a split to the secondary RAN.
	// Their TEIDs are allocated by the SMF or, when the UPF advertises FTUP, chosen by
	// the UPF.
	mranUlTeid, sranUlTeid := ulTeidsFromPDUSessionResourceSetupRequest(t, ngapPdu)

	// The QoS flows of the session, told apart by the 5QIs of the subscription data
	// (json/webconsole-subscription-data-it.json): the default flow stays on the master
	// RAN, the flow of the flow rule for ONE_IP moves to the secondary RAN and back.
	defaultQfi := qfiFromPDUSessionResourceSetupRequest(t, ngapPdu, 9)
	oneIpQfi := qfiFromPDUSessionResourceSetupRequest(t, ngapPdu, 8)
	require.NotEqual(t, defaultQfi, oneIpQfi)

	// send ngap PDU Session Resource Setup Response (no DC yet — plain, master-only response)
	sendMsg, err = GetPDUSessionResourceSetupResponse(10, ue.AmfUeNgapId, ue.RanUeNgapId, IT_IP)
	assert.Nil(t, err)
	_, err = mranConn.Write(sendMsg)
	assert.Nil(t, err)

	time.Sleep(1 * time.Second)

	mranDlTeid := "\x00\x00\x00\x01"
	sranDlTeid := "\x00\x00\x00\x02"

	// ping test before DC is enabled: master RAN works, secondary RAN has no QoS flow
	// mapping yet so its uplink probe should get no reply.
	t.Run("ping test before DC is enabled", func(t *testing.T) {
		t.Run("ping test via master RAN", func(t *testing.T) {
			icmpTestDC(t, mupfConn, mranUlTeid, EIGHT_IP, false)
			icmpTestDC(t, mupfConn, mranUlTeid, ONE_IP, false)
		})

		t.Run("ping test via secondary RAN", func(t *testing.T) {
			icmpTestDC(t, supfConn, sranUlTeid, ONE_IP, true)
		})
	})

	// ============================================
	// PDU Session Resource Modify Indication: dynamically enable DC by adding the
	// secondary RAN's QoS flow mapping to the already-established PDU session.
	// ============================================
	sendMsg, err = GetPDUSessionResourceModifyIndication(10, ue.AmfUeNgapId, ue.RanUeNgapId, true, mranDlTeid, sranDlTeid, defaultQfi, oneIpQfi)
	assert.Nil(t, err)
	_, err = mranConn.Write(sendMsg)
	assert.Nil(t, err)

	// receive PDU Session Resource Modify Confirm
	n, err = mranConn.Read(recvMsg)
	assert.Nil(t, err)
	ngapPdu, err = ngapMessage.Parse(recvMsg[:n])
	assert.Nil(t, err)
	require.True(t, ngapPdu.MessageType() == ngapMessage.MessageTypeSuccessfulOutcome &&
		ngapPdu.ProcedureCode() == ngapMessage.ProcedureCodePDUSessionResourceModifyIndication,
		"No PDU Session Resource Modify Confirm received.")
	modifyConfirm, ok := ngapPdu.(*ngapMessage.PDUSessionResourceModifyConfirm)
	require.True(t, ok)
	if modifyConfirm.PDUSessionResourceFailedToModifyListModCfm != nil {
		t.Fatalf("PDU session modify indication (enable DC) failed")
	}
	// The confirm of the split gives the session's UL tunnel and the split tunnel's UL
	// (TS 23.502 4.14.1): the same UPF ends as the PDU Session Resource Setup Request.
	cfmUlTeid, cfmSplitUlTeid := ulTeidsFromPDUSessionResourceModifyConfirm(t, modifyConfirm)
	require.Equal(t, mranUlTeid, cfmUlTeid, "UL TEID of the master RAN changed by the split")
	require.Equal(t, sranUlTeid, cfmSplitUlTeid,
		"UL TEID of the split differs from the Additional UL NG-U UP TNL Information")

	time.Sleep(1 * time.Second)

	// ping test after DC is enabled: both master and secondary RAN should now work.
	t.Run("ping test after DC is enabled", func(t *testing.T) {
		t.Run("ping test via master RAN", func(t *testing.T) {
			icmpTestDC(t, mupfConn, mranUlTeid, EIGHT_IP, false)
		})

		t.Run("ping test via secondary RAN", func(t *testing.T) {
			icmpTestDC(t, supfConn, sranUlTeid, ONE_IP, false)
		})
	})

	// ============================================
	// PDU Session Resource Modify Indication: dynamically disable DC by removing the
	// secondary RAN's QoS flow mapping again.
	// ============================================
	sendMsg, err = GetPDUSessionResourceModifyIndication(10, ue.AmfUeNgapId, ue.RanUeNgapId, false, mranDlTeid, sranDlTeid, defaultQfi, oneIpQfi)
	assert.Nil(t, err)
	_, err = mranConn.Write(sendMsg)
	assert.Nil(t, err)

	// receive PDU Session Resource Modify Confirm
	n, err = mranConn.Read(recvMsg)
	assert.Nil(t, err)
	ngapPdu, err = ngapMessage.Parse(recvMsg[:n])
	assert.Nil(t, err)
	require.True(t, ngapPdu.MessageType() == ngapMessage.MessageTypeSuccessfulOutcome &&
		ngapPdu.ProcedureCode() == ngapMessage.ProcedureCodePDUSessionResourceModifyIndication,
		"No PDU Session Resource Modify Confirm received.")
	modifyConfirm, ok = ngapPdu.(*ngapMessage.PDUSessionResourceModifyConfirm)
	require.True(t, ok)
	if modifyConfirm.PDUSessionResourceFailedToModifyListModCfm != nil {
		t.Fatalf("PDU session modify indication (disable DC) failed")
	}
	cfmUlTeid, _ = ulTeidsFromPDUSessionResourceModifyConfirm(t, modifyConfirm)
	require.Equal(t, mranUlTeid, cfmUlTeid, "UL TEID of the master RAN changed by the end of the split")

	time.Sleep(1 * time.Second)

	// ping test after DC is disabled: master RAN still works, secondary RAN's mapping
	// is gone again so its uplink probe should get no reply.
	t.Run("ping test after DC is disabled", func(t *testing.T) {
		t.Run("ping test via master RAN", func(t *testing.T) {
			icmpTestDC(t, mupfConn, mranUlTeid, EIGHT_IP, false)
			icmpTestDC(t, mupfConn, mranUlTeid, ONE_IP, false)
		})

		t.Run("ping test via secondary RAN", func(t *testing.T) {
			icmpTestDC(t, supfConn, sranUlTeid, ONE_IP, true)
		})
	})
}

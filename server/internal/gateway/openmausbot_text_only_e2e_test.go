package gateway

import "testing"

func TestManagedOpenMausBotTextOnlyModelEndToEnd(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, false, false, false, false)
}

func TestManagedOpenMausBotLegacyCatalogEndToEnd(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, true, true, false, false)
}

func TestManagedOpenMausBotToolRevocationDuringTurnEndToEnd(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, true, false, true, false)
}

package gateway

import "testing"

func TestManagedOpenMausBotTextOnlyModelEndToEnd(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{})
}

func TestManagedOpenMausBotLegacyCatalogEndToEnd(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{hasTools: true, legacyCatalog: true})
}

func TestManagedOpenMausBotToolRevocationDuringTurnEndToEnd(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{hasTools: true, revokeDuringTurn: true})
}

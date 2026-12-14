.PHONY: pc bot test-bot-launcher
pc:
	npm --prefix clients/desktop/harness/desktop run start -- --force-renderer-accessibility

# The Portal owns this service process; PC windows do not start or stop it.
bot:
	node scripts/start-openmausbot.mjs

test-bot-launcher:
	node --test scripts/start-openmausbot.test.mjs

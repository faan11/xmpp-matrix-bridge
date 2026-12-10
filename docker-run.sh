#!/bin/bash
# Container entry point, modeled on mautrix-whatsapp's:
#  1. without /data/config.yaml: copy the example config and stop, so it can be edited;
#  2. without /data/registration.yaml: generate it and stop, so Synapse can load it;
#  3. otherwise: fix the permissions of /data and run the bridge as $UID:$GID.
#
# Environment:
#  SYNAPSE_ADDRESS  overrides homeserver.address in config.yaml when set.
#  Certificates (*.crt, PEM) mounted in /usr/local/share/ca-certificates are
#  added to the trusted CAs, e.g. for an XMPP server or Synapse with a private CA.

if [[ -z "$GID" ]]; then
	GID="$UID"
fi

BINARY=/usr/bin/xmpp-matrix-bridge

function fixperms {
	chown -R "$UID:$GID" /data
}

# Rebuild /etc/ssl/certs/ca-certificates.crt, which the bridge reads, with any extra CAs.
if ! update-ca-certificates; then
	echo "update-ca-certificates failed: check the certificates in /usr/local/share/ca-certificates" >&2
	exit 1
fi

if [[ ! -f /data/config.yaml ]]; then
	cp /opt/xmpp-matrix-bridge/config.example.yaml /data/config.yaml
	fixperms
	echo "Didn't find a config file."
	echo "Copied the example config to /data/config.yaml"
	echo "Edit it (at least homeserver.domain and bridge.permissions, and homeserver.address"
	echo "unless SYNAPSE_ADDRESS is set), then start the container again to generate the registration file."
	exit
fi

# Map the container's parameters to bridgev2's environment overrides,
# which only work if the config enables them with this prefix.
ENV_PREFIX="$(yq e '.env_config_prefix // ""' /data/config.yaml)"
if [[ -n "$SYNAPSE_ADDRESS" ]]; then
	if [[ "$ENV_PREFIX" != "XMPPBRIDGE_" ]]; then
		echo "SYNAPSE_ADDRESS is set, but /data/config.yaml has env_config_prefix: '$ENV_PREFIX'." >&2
		echo "Set env_config_prefix: XMPPBRIDGE_ in the config to use it." >&2
		exit 1
	fi
	export XMPPBRIDGE_HOMESERVER__ADDRESS="$SYNAPSE_ADDRESS"
	echo "Using Synapse at $SYNAPSE_ADDRESS (SYNAPSE_ADDRESS)"
fi

if [[ ! -f /data/registration.yaml ]]; then
	$BINARY -g -c /data/config.yaml -r /data/registration.yaml || exit $?
	fixperms
	echo "Didn't find a registration file."
	echo "Generated one at /data/registration.yaml"
	echo "Add it to app_service_config_files in Synapse's homeserver.yaml, restart Synapse,"
	echo "then start this container again."
	exit
fi

cd /data
fixperms
exec su-exec "$UID:$GID" $BINARY -c /data/config.yaml

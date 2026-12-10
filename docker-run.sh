#!/bin/bash
# Container entry point, modeled on mautrix-whatsapp's:
#  1. without /data/config.yaml: copy the example config and stop, so it can be edited;
#  2. without /data/registration.yaml: generate it and stop, so Synapse can load it;
#  3. otherwise: fix the permissions of /data and run the bridge as $UID:$GID.

if [[ -z "$GID" ]]; then
	GID="$UID"
fi

BINARY=/usr/bin/xmpp-matrix-bridge

function fixperms {
	chown -R "$UID:$GID" /data
}

if [[ ! -f /data/config.yaml ]]; then
	cp /opt/xmpp-matrix-bridge/config.example.yaml /data/config.yaml
	fixperms
	echo "Didn't find a config file."
	echo "Copied the example config to /data/config.yaml"
	echo "Edit it (at least homeserver.address, homeserver.domain and bridge.permissions),"
	echo "then start the container again to generate the registration file."
	exit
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

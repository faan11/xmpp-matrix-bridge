-- v0 -> v1: Latest revision
CREATE TABLE xmpp_omemo_device (
	login_id         TEXT   PRIMARY KEY,
	device_id        BIGINT NOT NULL,
	identity_key     bytea  NOT NULL,
	signed_prekey_id BIGINT NOT NULL,
	next_prekey_id   BIGINT NOT NULL
);

CREATE TABLE xmpp_omemo_prekey (
	login_id TEXT   NOT NULL,
	key_id   BIGINT NOT NULL,
	record   bytea  NOT NULL,
	PRIMARY KEY (login_id, key_id)
);

CREATE TABLE xmpp_omemo_signed_prekey (
	login_id TEXT   NOT NULL,
	key_id   BIGINT NOT NULL,
	record   bytea  NOT NULL,
	PRIMARY KEY (login_id, key_id)
);

CREATE TABLE xmpp_omemo_session (
	login_id  TEXT   NOT NULL,
	jid       TEXT   NOT NULL,
	device_id BIGINT NOT NULL,
	record    bytea  NOT NULL,
	PRIMARY KEY (login_id, jid, device_id)
);

CREATE TABLE xmpp_omemo_identity (
	login_id     TEXT   NOT NULL,
	jid          TEXT   NOT NULL,
	device_id    BIGINT NOT NULL,
	identity_key bytea  NOT NULL,
	PRIMARY KEY (login_id, jid, device_id)
);

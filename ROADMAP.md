# Features & roadmap

* Matrix → XMPP
  * [x] Plain text
  * [x] Formatting as message styling (XEP-0393): bold, italic, strikethrough, code, code blocks, quotes
  * [x] Emotes (`/me`)
  * [x] Media and files (XEP-0363 HTTP upload + XEP-0066 OOB), captions as a second message
  * [x] Voice messages, GIFs and stickers (as audio, video and image files)
  * [x] Location (as a `geo:` URI)
  * [x] Replies (XEP-0461, without quoted fallback text)
  * [x] Edits (XEP-0308)
  * [x] Redactions (XEP-0424)
  * [x] Reactions (XEP-0444)
  * [x] Typing notifications (XEP-0085)
  * [x] Read receipts (XEP-0333 displayed markers)
  * [x] OMEMO encryption (XEP-0384 0.3) for contacts with OMEMO devices, files as `aesgcm://` (XEP-0454)
* XMPP → Matrix
  * [x] Plain text
  * [x] Message styling (XEP-0393) to Matrix formatting
  * [x] Attachments (XEP-0066 OOB, when the body is the URL): images, video, audio (voice messages as audio), files
  * [ ] Media metadata (duration, thumbnails) and voice-message display in Matrix
  * [x] OMEMO-encrypted messages and files (XEP-0384 0.3, XEP-0454)
  * [ ] OMEMO 2 (`urn:xmpp:omemo:2`)
  * [ ] OMEMO trust management from Matrix (fingerprints, verification); devices are trusted blindly
  * [ ] Signed prekey rotation
  * [x] Replies (XEP-0461, fallback text stripped)
  * [x] Corrections (XEP-0308)
  * [x] Retractions (XEP-0424)
  * [x] Reactions (XEP-0444)
  * [x] Typing notifications (XEP-0085)
  * [x] Read markers (XEP-0333) and delivery receipts (XEP-0184)
  * [x] Contact names (roster, vCard) and avatars (vCard, XEP-0153 updates)
  * [ ] User avatars via PEP (XEP-0084)
  * [ ] Presence
* Double puppeting
  * [x] Messages sent from other XMPP clients appear as the user's own Matrix account (XEP-0280 carbons)
  * [x] Read markers sent from other XMPP clients mark the chat as read on Matrix
* Chats
  * [x] 1:1 chats, created when a message arrives
  * [x] Starting a chat from Matrix with an XMPP address
  * [x] Contact list (roster)
  * [ ] Group chats (XEP-0045 MUC)
  * [ ] Bookmarks (XEP-0402) to join group chats automatically
  * [x] Subscription requests (accept/deny from the bot chat; contacts added when starting a chat)
* History
  * [x] Backfill of new rooms from the server archive (XEP-0313 MAM)
  * [x] Catching up on messages missed while the bridge was offline (MAM)
  * [ ] Backfilling OMEMO-encrypted history
* Connection
  * [x] SRV lookup, STARTTLS and direct TLS, SCRAM (with channel binding) and PLAIN
  * [x] Reconnection with backoff, keepalive pings
  * [ ] Stream management (XEP-0198)
  * [ ] Login tokens instead of a stored password (SASL2 / XEP-0484 FAST)

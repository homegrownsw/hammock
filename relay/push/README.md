# Hammock push relay

A Cloudflare Worker that holds Hammock's APNs key and Firebase service
account, and forwards notifications to phones: iPhones through APNs,
Android phones through Firebase Cloud Messaging (FCM). Each Mac encrypts
notifications with a key only the phone has (AES-256-GCM), and the phone
(the iPhone's notification extension, the Android app's messaging service)
decrypts them, so the relay never sees what a notification says. See
ADR-0007.

What it does see: each phone's device token, which service it's for, and
(an iPhone's) whether it's a development build; and for each notification,
the phone's relay id, the ciphertext, when it was sent and from which
address, and three hints it passes to Apple or Google: a thread and a collapse tag (keyed hashes of the pane's
or request's id, unique to the phone: they say two notifications are about
the same thing, not what it is) and the category (`join`, `grant` or
`hammockkey`, which says whether it's someone asking to join, an agent
asking permission, or a Hammock Key request). Each send also carries a
sender tag, a keyed hash unique to that Mac and phone, so a phone can
turn away a Mac it forgot: the relay can tell how many Macs send to a
phone, but not which, nor match a Mac across phones. The phone takes everything
it shows, the category included, from the decrypted note, and shows
nothing of one it can't decrypt or that was sent over an hour ago.

**Live Activities are the exception.** An iPhone with Live Activities
turned on (Settings ▸ Notifications; off unless you turn it on) is sent
its Lock Screen and Dynamic Island activity through here in plain text:
Apple draws a Live Activity from its content itself, so it can't be
encrypted for the phone. With them on, the relay (and Apple) see your
agents' names, their Groups and tabs, and what each is doing or asking,
as it passes; it's sent to the activity's own token, which the Mac sends
with it, and the relay keeps neither. Android's Live Activity is in its
encrypted notifications, like anything else.

## Set up

1. **APNs key.** developer.apple.com ▸ Certificates, IDs & Profiles ▸ Keys ▸
   + ▸ "Apple Push Notifications service (APNs)". Download the `.p8` (once
   only) and note its Key ID. The team id is 2G974K78BH.
2. **Cloudflare.** `npx wrangler login`, then from this folder:

   ```sh
   npx wrangler d1 create hmk-push           # paste its id into wrangler.toml
   npx wrangler d1 migrations apply hmk-push --remote
   npx wrangler secret put APNS_KEY < AuthKey_XXXXXXXXXX.p8
   echo XXXXXXXXXX | npx wrangler secret put APNS_KEY_ID
   echo 2G974K78BH | npx wrangler secret put APNS_TEAM_ID
   npx wrangler secret put FCM_SERVICE_ACCOUNT < service-account.json
   npx wrangler deploy                         # https://hmk-push.<you>.workers.dev
   ```

   The database's tables are in `migrations/`. (A database set up before
   migrations, from the old `schema.sql`, takes them too: the first only
   creates what's missing.)

   Ours also answers at https://push.homegrownsw.com (`routes` in wrangler.toml; the deploy makes its DNS
   record, as homegrownsw.com's DNS is on Cloudflare), the URL the Android app and iPhone builds after
   iOS-v2026.6.0 use. It still answers at hmk-push.homegrownsw.workers.dev, where iPhone builds up to
   iOS-v2026.6.0 register; both reach the same Worker and database, so a phone's id works at either. Macs
   send to the domain even for a phone that names the workers.dev address (`relayMoved` in
   `internal/daemon/push.go`). Without a domain on Cloudflare, take `routes` out.

   **Firebase (for Android phones).** console.firebase.google.com ▸ add a project, then add an Android
   app to it with the Android app's package name (its `google-services.json` goes in the Android app).
   Project settings ▸ Service accounts ▸ Generate new private key downloads the service account's JSON:
   that whole file is `FCM_SERVICE_ACCOUNT` (the relay reads `project_id`, `client_email` and
   `private_key` from it). Delete the download once it's a secret. Without it the relay still serves
   iPhones, and turns Android registrations away (501).
3. **Production.** Add the WAF rate-limiting rule (below, Costs and abuse) on push.homegrownsw.com. It only
   covers that domain: the workers.dev name bypasses it. Once the first iPhone release after iOS-v2026.6.0
   (the first built for the domain) is out and installed, set `workers_dev = false` in wrangler.toml and
   deploy. Not before: older iPhones still register there.
4. **The app.** Build the iOS app with the relay's URL:
   `HMK_PUSH_RELAY=https://hmk-push.<you>.workers.dev` as a build setting
   (`just ios-device` and `scripts/ios-testflight` pass it through, defaulting to ours,
   https://push.homegrownsw.com).

## Deploying a change

In this order, each time:

- [ ] `npm test`
- [ ] `npx wrangler d1 migrations apply hmk-push --remote`: migrations
      first, so the new worker never runs against an old table (the old
      worker is fine with the new one: it only adds columns).
- [ ] any new secret the change needs is set (`npx wrangler secret list`),
      e.g. `FCM_SERVICE_ACCOUNT` for Android phones (Set up, above)
- [ ] `npx wrangler deploy`
- [ ] the WAF rate-limiting rule is still in place on the relay's route
      (Security ▸ WAF ▸ Rate limiting rules), blocking every other path,
      and lets through every route the worker has (Routes, below).

Rows the old worker wrote between the two steps have no `last_used`;
they're forgotten 60 days from when they were created.

## Routes

- `POST /register {token, sandbox, provider?, id?, secret?}` → `{id, secret}`:
  a phone registering, 10 a minute per client address. `provider` is
  `"apns"` (the default: an iPhone, `token` its hex device token, `sandbox`
  true for a development build) or `"fcm"` (an Android phone, `token` its FCM
  registration token; `sandbox` is ignored). With the `id` and `secret`
  it had (a new token, the app reinstalled, or its weekly refresh, which
  keeps it from being forgotten), it keeps that id while the relay has it.
  Otherwise it gets a new one, which the relay makes: an id is never taken
  from the client, so a forgotten one never comes back (every Mac the phone
  ever paired with knows it, and could otherwise bring it back with its own
  token and read the other Macs' pushes). The phone then tells each Mac its
  new id when it next connects to it; until then that Mac's sends get a 404,
  and it stops sending to the phone. An earlier id for the same token stays
  (whoever learnt a phone's token can't cut it off) until it goes unused.
- `POST /unregister {id, secret}`: a phone dropping an id it no longer
  uses (the one it kept before its credentials moved to the Keychain).
- `POST /unregister {id, turn_away: {sender, secret}}` → `{turned_away: true}`:
  a phone turning away one computer it forgot, which may not have heard
  (it was off, or out of reach). `sender` is the tag that computer sends
  with each push; its sends then get a 404, as for an unknown phone, and
  it stops. The phone stays registered for its other computers. The secret
  goes inside `turn_away` so a relay from before it answers 404 instead of
  forgetting the phone; the phone tries again until it gets
  `turned_away`. The latest 64 per phone are kept, and go with the phone.

Rows are never deleted by token, not even when a request proves another
row's secret: that proves the row, not the token, so anyone who learnt a
phone's token could register a row of their own for it, prove its secret,
and cut the phone off. A phone drops its own old row with `/unregister`,
and the rest age out unused.
- `POST /send {id, payload, thread?, collapse?, category?, sender?}`: a Mac sending
  (ciphertext in `payload`), about 60 a minute per phone at most. Any
  category but `join`, `grant` and `hammockkey` is dropped. `sender` (also
  on Live Activities and `/clear`) is a keyed hash of the push key that
  Mac and phone share: 404 if the phone turned it away. Macs from before
  it send none, and are never turned away.
- `POST /send {id, live: {token, event, state, attributes?, alert?, stale?, dismiss?, priority?}}`:
  an iPhone's Live Activity (above), counted as a send. `event` is
  `start` (to the push-to-start token, with `attributes` and an `alert`),
  `update` or `end` (to the activity's update token, `dismiss` saying when
  an ended one goes). It goes to APNs with `apns-push-type: liveactivity`
  and the topic `<APNS_TOPIC>.push-type.liveactivity`, `attributes-type`
  `HammockActivityAttributes`, at priority 5 unless the Mac asks for 10.
  If APNs turns the token down, it answers 410 but keeps the phone: the Mac
  forgets the token, not the phone. An Android phone's is refused (400).
- `POST /clear {id, payload}`: a Mac saying what a notification was about
  is dealt with (answered, seen, withdrawn), so the phone takes it down. A
  silent background push (`content-available`, priority 5) carrying only
  the ciphertext, which names the notification; checked and counted as a
  send is. The relay learns when something was dealt with, not what. Macs
  ignore a relay that doesn't have it yet (a 404 here
  doesn't make them forget the phone, as one from `/send` does).

To an Android phone, both go as FCM HTTP v1 **data-only** messages (no
`notification` block, so the app always decrypts and builds the
notification itself), with a TTL of an hour. A send is `android.priority`
`high`, with `data` `{e, category?, thread?, collapse?}` (the ciphertext and
the same hints Apple gets; empty ones left out) and `android.collapse_key`
set to the collapse tag. A clear is priority `normal`, with `data`
`{clear: "1", e}`. FCM's `UNREGISTERED`, `SENDER_ID_MISMATCH` or an
`INVALID_ARGUMENT` about the token forgets the phone and answers 410, as
APNs' 410 and `BadDeviceToken` do.

Android needs no new routes, so no change to the WAF rule (below); nor do
Live Activities, which go through `/send`.

Any other path or method is turned away, as is a body over 4 KB. Every
route counts towards 200 requests a minute per client address; an IPv6
address counts by its /64, since one customer gets a whole /64.

A daily cron trigger forgets devices nothing has sent to (or registered)
for 60 days, so made-up registrations don't stay.

## Costs, and abuse

On Cloudflare's free plan a send costs one request and one D1 row read
(100,000 requests and 5 million reads a day), and a write at most once a
day per device (to keep its last use), so the relay handles about 100,000
notifications a day. The worker turns away whatever it can before touching
the database (junk paths, big bodies, malformed ids, too many requests from
one address or to one id), but **every request to a Worker counts**, even
one it refuses at once, and its own limits are per address: many addresses
together can still use up the free plan's daily requests and stop
notifications for everyone until the next day.

For production, also:

- add a **Cloudflare WAF rate-limiting rule** on the relay's route (it
  turns requests away before they reach the Worker, so they don't count),
  for example 300 requests a minute per IP to `/send`, `/clear`,
  `/register` and `/unregister`, and block every other path;
- or move to the **Workers Paid plan**, which has no daily request cap.

A stronger fix, not done yet: have the app prove itself to the relay with
App Attest or DeviceCheck when it registers, so only genuine copies of
Hammock can make ids.

Tests: `npm test` (a fake D1, rate limiter, APNs, and Google's token endpoint and FCM).

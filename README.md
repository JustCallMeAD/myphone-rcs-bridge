# myphone-rcs-bridge

A small helper program that lets [My Phone](https://github.com/JustCallMeAD) (a Windows app that links a PC to an Android phone) read and answer **Google Messages** conversations, RCS chats included, the same way Google Messages for web does.

My Phone starts the helper only when its "Google Messages on this PC" switch is on (it is off by default). The helper pairs with Google Messages through a QR code that you scan on the phone (Google Messages, Device pairing), then passes conversations and messages to My Phone.

## Unofficial

This uses the same connection as messages.google.com, through [libgm](https://github.com/mautrix/gmessages/tree/main/pkg/libgm) from mautrix-gmessages. It is not an official Google interface: Google can change or block it at any time, and only one web session is active at a time (opening Google Messages for web elsewhere pauses this one).

## How My Phone talks to it

One JSON object per line on standard input (commands) and standard output (replies and events). Logs go to standard error, at warning level. A few of the library's warnings carry what it could not read, so My Phone never keeps them.

Commands (each with a numeric `id`, answered by `{"id":…, "ok":true|false, …}`):

| `cmd` | Fields | Reply |
| --- | --- | --- |
| `start` | `session` (the JSON from a `session` event, or `null`), `pair` (true when the person asked to pair) | `pairing`: true when a QR code follows. Without a usable session and without `pair` it fails with `not_paired`: it never pairs by itself |
| `startGoogle` | `cookies` (Google sign-in cookies: SID, HSID, SSID, APISID, SAPISID, OSID, __Secure-1PSIDTS) | `pairing`: true; an `emoji` event follows, to tap on the phone |
| `conversations` | `limit`, optional `folder` (`inbox` or `archive`; both when left out) | `conversations`: list; `withoutId`: how many more came without an id; `partial`: the phone is rebuilding its messages, so something may be missing |
| `messages` | `conversationId`, `limit` | `messages`: list, oldest last; `withoutId` and `partial` as above |
| `send` | `conversationId`, `text`, optional `replyTo`, `sim`, `tmpId` (a UUID) | `tmpId`: the id the message comes back with; always answered within 95 seconds |
| `markRead` | `conversationId`, `messageId` | |
| `media` | `mediaId`, `key` (base64) | `data` (base64) |
| `fullMedia` | `messageId`, `partId` | asks the phone to put the whole file on Google's server; the message comes again with its `mediaId` |
| `sendMedia` | `conversationId`, `data` (base64), `name`, `mime`, optional `text`, `replyTo`, `sim`, `tmpId` | `tmpId`, within 95 seconds of the upload (3 minutes at most) |
| `react` | `conversationId`, `messageId`, `emoji`, `remove` | |
| `setTyping` | `conversationId` | |
| `newChat` | `numbers`, optional `groupName` | `conversation` |
| `deleteMessage` | `messageId` | |
| `deleteConversation` | `conversationId`, `phone` | |
| `archive` | `conversationId`, `archive` | |
| `sims` | | `sims`: the phone's SIM cards |
| `useHere` | | makes this the active Google Messages again, when it was opened somewhere else |
| `reconnect` | optional `force` | `reconnected`: opens the stream again at once when it is down, or with `force` in any case |
| `unpair` | | |
| `stop` | | |

Events: `qr` (`url` to show as a QR code), `emoji` (`emoji` to tap on the phone when pairing through the Google account), `paired`, `pairFailed`, `session` (keep it, encrypted, to `start` again later), `connected` (with the helper's `version` and the `library` version), `health` (counts since the last one, every half hour and a minute after something could not be read: `items` that came, `withoutId`, `undecoded`, `unknown`, `old`, and `lastItemSeconds`; never content), `conversation`, `message` (with `reactions`, `replyTo` and `tmpId`; `old`: true when it waited at Google while the helper was away), `typing`, `state` (`connected`, `retrying`, `phoneNotResponding` or `otherSessionActive`), `resync` (look for what was missed; `reason` is `active`, `silence`, `resumed`, `throttle` or `rebuilt`), `noId` (something came without its id and was left out), `refused` (Google no longer takes this pairing), `disconnected`, `unpaired`.

A failed command has a `code`. For a send: `send_phone_asleep` (Google has it), `send_unconfirmed` (it may have gone), `send_rejected`, `send_refused_unknown`, `send_refused_for_now`, `send_not_default`, `send_no_sim`, `send_account_switch`, `send_unpaired`, `no_conversation`, `send_failed`. For anything else: `no_answer` (the phone or the network did not answer) or `request_failed` (refused).

## Building

```
go build -trimpath -ldflags "-s -w" -o myphone-rcs-bridge.exe .
```

## Licence

GNU Affero General Public License v3.0 or later, the same as mautrix-gmessages, whose libgm this program uses. See [LICENSE](LICENSE).

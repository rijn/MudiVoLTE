# Changelog

Notable changes to MudiVoLTE. The version is in `package/VERSION`; the
packages and their checksums are on the
[releases page](https://github.com/xarvel/MudiVoLTE/releases).

## 0.4.3 (2026-12-23)

- Fixed: incoming calls with an operator whose P-CSCF puts a quoted
  parameter into its Via header (`oc-algo="loss"`, Telefonica Germany,
  [#1](https://github.com/xarvel/MudiVoLTE/issues/1)). The router sent
  that Via back damaged in its answers, so the network matched none of
  them to the call: the phone rang and answered, the caller kept hearing
  the ringing, and no sound came. Seen in a capture of such a call.

## 0.4.2 (2026-12-22)

- Fixed: over IPv6, an answered incoming call had no sound and dropped
  after half a minute ([#1](https://github.com/xarvel/MudiVoLTE/issues/1)).
  When the P-CSCF asked for `rport`, the router answered with a broken Via
  header (`;rport;received` without values), so the operator never got the
  answer and never connected the call. Outgoing calls were not affected.

## 0.4.1 (2026-12-22)

- Registration with operators whose P-CSCF lists a mechanism without SPIs
  and ports next to a complete one (Telefonica Germany, [#1](https://github.com/xarvel/MudiVoLTE/issues/1)):
  the router takes the complete one. Before, it took the one the P-CSCF
  preferred and failed with "SPI 0 is reserved". When no mechanism is
  complete, the log shows the Security-Server header.

## 0.4.0 (2026-12-21)

- Fixed: in 0.3.0 the caller heard silence, not the ringing or the
  announcement, when the network sent its own tones before the answer. The
  router's firewall dropped that sound, because nothing had gone out to the
  network yet; the router now sends short silence until the answer. The
  microphone still opens only then.
- The mode of the line (External VoLTE Stack or the modem's own VoLTE) can be
  switched on the GL admin panel page, in LuCI, on the touchscreen with
  MudiScreen, and with `mudi-volte mode external | builtin`. A router that
  cannot run the built-in mode says why before anything changes; when the
  modem refuses the settings, the line stays in the mode it was in.
- An SMS wakes a sleeping phone: when Linphone has no connection to the
  router, the phone gets a push, signs in and receives the SMS. It needs the
  push account that calls use. The push names a random message ID, not the
  sender or the text.
- After a GL firmware update with Keep Settings the package installs itself
  again at the first start of the new firmware, from a copy it keeps in
  `/etc/mudi-volte/package.ipk`. This works for updates made with this version
  or a later one installed.
- AMR (narrowband) to the network in External VoLTE mode, for operators and
  numbers without AMR-WB that take no G.711 either; before, such calls failed.
  AMR-WB stays first.
- `mudi-volte setup --lte-only` also turns 5G standalone off in the modem;
  5G NSA stays. `mudi-volte uninstall` gives the setting back. Not for
  `voice=builtin`, where setup does not look at the option, and not tested on
  a live modem yet.
- When the operator refuses a call, the log has the reason it gives (the
  `Reason` and `Warning` headers), not only the code.

## 0.3.0 (2026-12-20)

- A second way to carry the line, on the modem's own voice stack
  (`voice=builtin`, experimental): the modem registers with IMS itself, the
  service drives its calls with AT commands and moves the sound through a
  voice graph of its own in the modem's audio processor. The phones,
  encryption, pushes and SMS work as before. It needs the new kernel module
  `mudi_voicemem` (GPL-2.0, `src/kmod/`, built with `scripts/build-kmod.sh`
  for the firmware's kernel) and the new `mudi-diag-helper`. Tested on GL
  4.10.4 with incoming and outgoing calls in AMR-WB and AMR-NB, hangup from
  either side, rejection while ringing and DTMF. A second caller during a
  call is turned away as busy and listed among the missed calls. See "The
  modem's own voice stack" in the README and section 4.6 of
  `docs/PROTOCOLS.md`.
- IMS over IPv6 for operators whose IMS APN is IPv6 only
  ([#1](https://github.com/xarvel/MudiVoLTE/issues/1)): the service finds
  the IMS connection's IPv6 address and P-CSCFs when it has no IPv4, and
  registration, IPsec, calls and SMS run over IPv6. The data call asks for
  IPv6 too when IPv4v6 and IPv4 are refused. New option `ims_family`
  (`auto`, `ipv4`, `ipv6`); a family the connection does not have is
  reported without radio restarts. Networks with IPv4 work as before. Not
  tested on a live IPv6-only network yet.
- Early media: the network's tones and announcements before the answer
  ("the number is not available") reach the phone when the network allows
  them (`P-Early-Media`); the phone's microphone reaches the network only once
  the callee answers.
- `mudi-volte report`: a report for an issue, with numbers, the IMSI, the
  IMEI, tokens and phone names masked.
- `voice=builtin`: `mudi-volte setup` checks the kernel module, the modem
  firmware and the package before it changes the modem, and stops without a
  restart when one does not fit. The modem's SMS over IMS is turned off
  (`ims_sms`), so outgoing SMS go over SGs: with it on, the tested network
  refused them all.
- National numbers without a trunk 0 (Chile, Spain, Portugal, Poland, Cyprus
  and others), with another trunk prefix (Russia 8, North America 1) and with
  a 0 that is part of the number (Italy) go out in the international format;
  callers of `incoming=allow` match with or without their country code.
- SMS with é, ñ, ü, ¿, ¡, £ and the other Latin-1 letters of the GSM alphabet
  go as GSM 7-bit (160 characters), not UCS-2 (70).
- Settings for an operator in UCI: `ims_apn`, `ims_profile`, `pcscf_port`,
  `ipsec_offers`, `net_codecs`, `domain`, `smsc`, `imei`; the log says which
  IMS profile was taken. Country codes for more of Latin America, Asia and
  Africa. A 5G standalone cell no longer stops the line from coming up (not
  tested on such a network). `.gitattributes` keeps the scripts in LF on
  Windows checkouts.
- The `Via` of the reg-event subscription and the `Call-ID` of outgoing
  calls and SMS were malformed for an IPv6 address.

## 0.2.0 (2026-11-23)

- The phone line on the router's touchscreen: the package brings an app for
  MudiScreen, an open user interface for the Mudi 7 display
  (`/usr/share/mudi-screen/apps/volte`). It shows the line, the phones and
  the missed calls, and a missed call lights the display with a notice that
  carries no number. Without MudiScreen nothing changes.
- A call on the line shows while it is on: `mudi-volte status` has a line for
  it (with the number masked), and on MudiScreen an incoming call lights the
  display with a notice until it is answered, and the card, the lock screen
  and the status bar show the call with its running time. The lock screen and
  the notices show no number.
- `mudi-volte phone screen` gives the display back to the program that had
  it, MudiScreen or GL.iNet's screen.
- MudiScreen is optional: without it, or with GL.iNet's own screen in use,
  the line works as before.
- Airplane mode is left alone. With the radio off on the router (GL's
  airplane mode, from the admin panel or the touchscreen), the service waits
  until it is on again, as "the radio is off (airplane mode)". Before, it
  took the missing connection for a failure, and after two of them turned the
  radio back on (AT+CFUN=4, then 1), ending the airplane mode within minutes.

## 0.1.0 (2026-11-14)

First public release: calls and SMS on the GL.iNet Mudi 7 through Linphone
on the router's Wi-Fi, phone setup by one-time QR codes, encrypted calls
(SIP over TLS, SRTP) with an option to close the unencrypted SIP ports,
pushes for phones in the background through subscribe.linphone.org, pages in
the GL admin panel and LuCI, calls away from home over Tailscale. A GL
firmware update with Keep Settings keeps the phones and the data of the
package, so installing the package again brings the line back.

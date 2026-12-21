# MudiVoLTE: calls and SMS on the GL.iNet Mudi 7

The GL.iNet Mudi 7 (GL-E5800) has a 5G modem, the Quectel RG650V, that officially
does data only: calls to its SIM go nowhere. MudiVoLTE turns the router into a
phone line for that SIM. Phones on the router's Wi-Fi run a free SIP app
(Linphone): they ring on incoming calls and place outgoing calls through the SIM,
with sound both ways, and get the SIM's SMS as chat messages, which they can
answer.

Everything runs on the router itself. It is one OpenWrt package, `mudi-volte`,
installed with one command.

**Tested:** Mudi 7 with GL firmware 4.10.0 and a European operator's SIM,
Linphone on Android and iPhone. Incoming and outgoing calls in wideband (AMR-WB
to the network, G.722 to the phone), calls between the phones, SMS both ways
between the network and a SIP phone, phone setup by QR code, encrypted calls
(SIP over TLS, SRTP), incoming calls on an iPhone with Linphone in the
background (push), a phone away from home over Tailscale (sign-in and the echo
test), web pages in the GL admin panel and LuCI, incoming calls with a second
SIM or the built-in eSIM active next to the SIM of the line. On 4.10.2: the
firmware update from 4.10.0 with Keep Settings, registration, and an incoming
call answered on an iPhone woken by a push.

> **Before you start.** Emergency numbers (112, 911, 999 and the like) are
> not guaranteed to work through MudiVoLTE: keep a phone with its own SIM for
> them. Running the operator's IMS client on a router may be against the
> terms of your mobile contract; check them. MudiVoLTE is a personal project,
> tested with one operator, and comes without any warranty (see
> [LICENSE](LICENSE)).

## What you need

- A GL.iNet Mudi 7 (GL-E5800) with GL firmware 4.x.
- A SIM in slot 1 from an operator that offers VoLTE on it. Tested with one
  European operator. Others should work if they allow VoLTE for the SIM; please
  open an issue and tell how it went. A second SIM or the built-in eSIM can stay
  in the router, but the phone line is always the SIM in slot 1 (see
  [Known limitations](#known-limitations)).
- A phone, tablet or computer with Linphone (free: Android, iPhone, macOS,
  Windows, Linux).
- Optionally: a free account at
  [subscribe.linphone.org](https://subscribe.linphone.org), so that calls ring
  on an iPhone while Linphone is in the background (see
  [Phones in the background](#phones-in-the-background)).
- A computer with SSH for the installation. SSH is built into macOS, Linux and
  Windows 10/11.

## Install

**1. Log in to the router.** Connect your computer to the router's Wi-Fi or LAN
port. Open a terminal (Terminal on macOS and Linux, PowerShell on Windows) and
run:

```sh
ssh root@192.168.8.1
```

The password is the router's admin password, the one you use for its web panel.

**2. Run the installer.**

```sh
wget -qO- https://github.com/xarvel/MudiVoLTE/releases/latest/download/install.sh | sh
```

The installer checks that the router is a Mudi 7, downloads the package, checks
its checksum, installs it and starts the setup. The setup checks the modem and
the SIM, creates a phone account named `phone` and asks:

```
Switch the modem and restart the router now? [Y/n]
```

Press Enter. The router restarts once: Wi-Fi and the internet are down for 2-3
minutes.

**3. Connect your phone.**

1. Connect the phone to the router's Wi-Fi (not to the guest network).
2. Install Linphone from Google Play or the App Store.
3. Log in to the router again (`ssh root@192.168.8.1`) and run
   `mudi-volte phone show phone`. A QR code appears right in the terminal.
4. In Linphone choose "Scan QR code" (in the assistant on the first start, or
   under "Fetch remote configuration") and scan the code. Linphone sets up the
   account by itself.

**4. Check that it works.** Call `600` from Linphone: you hear yourself. This
echo test does not use the mobile network. Then call the SIM's number from
another phone: Linphone rings. On the router, `mudi-volte status` shows the
state of the line:

```
# mudi-volte status
Service: online, registered for 2m0s
Number:  +447700900000
Network: LTE, IMS on rmnet_data1 (198.51.100.207), P-CSCF 192.0.2.28, 192.0.2.20
Phones:  phone
Modem:   External VoLTE mode
```

That's all. The service starts by itself whenever the router starts.

### Other ways to install

**No internet on the router.** On a computer, download `install.sh` and
`mudi-volte_<version>_aarch64_cortex-a53.ipk` from the
[releases page](https://github.com/xarvel/MudiVoLTE/releases). Copy both to
the router, log in and run the installer with the package file:

```sh
scp -O install.sh mudi-volte_*_aarch64_cortex-a53.ipk root@192.168.8.1:/tmp/
ssh root@192.168.8.1
sh /tmp/install.sh /tmp/mudi-volte_*_aarch64_cortex-a53.ipk
```

**Without SSH.** The `.ipk` also installs from the router's web interface: GL
admin panel > System > Advanced Settings (LuCI) > System > Software > Upload
Package. Then open Applications > Calls & SMS in the GL admin panel (or LuCI >
Services > Calls & SMS) and press "Set up and restart the router". Reload the
admin panel first if the new menu entry does not show. LuCI is not part of the
stock firmware; the Advanced Settings page of the GL admin panel offers to
install it. The same Software page removes the package again (see
[Uninstall](#uninstall)); restart the router afterwards.

## Phones

The QR code of a phone is on the web page (Applications > Calls & SMS in the GL
admin panel, or LuCI > Services > Calls & SMS; Phones > "Connect / QR code") and
in the terminal: `mudi-volte phone show NAME`.
`mudi-volte phone screen NAME` shows it on the router's own display for 90
seconds.

The code links to `http://192.168.8.1:8060/p/<token>`, where the router hands the
phone its account. Besides the account, the code switches on G.722 in Linphone
(Linphone ships with it off, so calls would be narrowband) and, on Android, the
keep-alive service, so that calls ring at once. Each code shown is a new link,
and it works once, within 15 minutes (on the router's display, as long as the
code is there), and only on the router's own network. The first phone to
fetch it uses it up, and the phone's other codes with it; removing the phone
or giving it a new password ends them too. A photo of an old code is worth
nothing, but do not share a fresh one: it signs a phone in.

The code also sets up encrypted calls: SIP over TLS (port 5061) and SRTP for
the sound (see [Encryption](#encryption)). A phone set up with an earlier
version calls without encryption until you scan its code again.

Other SIP apps, or Linphone set up by hand: add a SIP account with the settings
that `mudi-volte phone show NAME` prints, and enable the G.722 codec for wideband
sound. The app must sign in with Digest authentication in its `qop=auth` form,
as every current one does; the old form without `qop` is refused, because a
copy of such a sign-in could be sent again.

| Field | Value |
|---|---|
| Username | the phone's name, e.g. `phone` |
| Password | from `mudi-volte phone show NAME` |
| Domain | the router's address, `192.168.8.1` by default |
| Transport | UDP, or TLS on port 5061 with SRTP media encryption |

- **Android:** allow Linphone to run without battery restrictions, or incoming
  calls ring several seconds late or not at all. With a linphone.org account set
  on the router, a push wakes Linphone if the system stops it anyway.
- **iPhone:** iOS stops SIP apps in the background. With a linphone.org account
  set on the router, a push wakes Linphone for every call (see
  [Phones in the background](#phones-in-the-background)); without one, incoming
  calls ring only while Linphone is open. Outgoing calls work as usual.

More phones: `mudi-volte phone add NAME`. An incoming call rings all of them,
and the first to answer gets it. Phones call and message each other by name or
by short number (201, 202, ...; `mudi-volte phone list` shows them). Such calls
and messages stay on the router's Wi-Fi and cost nothing.

## Messages (SMS)

A new SMS to the SIM goes to every phone as a message: Linphone shows a
conversation with the sender's number. A reply in that conversation, or a new
message to any number, goes out as an SMS through the modem, to the numbers
that outgoing calls may reach (`dial`). A message to `600` comes straight back:
that checks the chat without the mobile network.

- A phone that is not connected gets the SMS when it connects again (within 7
  days). The SMS that were on the router before MudiVoLTE stay there.
- Only SMS to the SIM in slot 1 go to the phones. What a second SIM receives
  stays on the SMS page of the GL admin panel.
- Linphone marks a message as sent when the modem has sent the SMS, and as
  failed when it could not. If sending takes longer than 20 seconds, the
  message shows as sent, and a failure later arrives as a message in the same
  conversation.
- The SMS stay on the router as before: on the SMS page of the GL admin panel,
  on the MudiVoLTE web page and with `mudi-volte sms`.
- A message in the GSM alphabet (Latin letters, with é, è, ñ, ü, ö, ä, ß, ø, å
  and the like, ¿, ¡, £, §) takes 160 characters an SMS; any other letter (á,
  č, Cyrillic, emoji) makes the whole message UCS-2, 70 characters an SMS.
- To keep SMS off the phones, turn off "SMS on the phones" on the web page, or
  `uci set mudi-volte.main.sms=0 && uci commit mudi-volte && mudi-volte restart`.

## On the router's screen

The line needs nothing on the router's display: with GL.iNet's own screen it
works the same. When the router runs
[MudiScreen](https://github.com/xarvel/MudiScreen), an open user interface for
its touchscreen, the line has a card of its own there with the phones and the
missed calls, and a call shows while it is on: an incoming call lights the
display with a notice until it is answered, and the card, the lock screen and
the status bar show the call with its running time. A missed call lights the
display with a notice too. The lock screen and the notices show no number,
because they show before the passcode; the number shows behind it, on the
card and the page of the line. The package keeps this app in
`/usr/share/mudi-screen/apps/volte`; without MudiScreen the files do nothing
and the notices go nowhere.

<table>
  <tr>
    <td align="center"><img src="docs/screenshots/call-incoming.png" width="240" alt="A notice for an incoming call on MudiScreen"><br><sub>An incoming call lights the display</sub></td>
    <td align="center"><img src="docs/screenshots/call-home.png" width="240" alt="The call on the home screen of MudiScreen"><br><sub>The call and its running time</sub></td>
    <td align="center"><img src="docs/screenshots/call-page.png" width="240" alt="The page of the line during a call"><br><sub>The page of the line, behind the passcode</sub></td>
  </tr>
</table>

## Everyday commands

| Command | What it does |
|---|---|
| `mudi-volte status` | Is the SIM registered, which phones are connected, the call on the line |
| `mudi-volte missed` | Calls that no phone answered: time, number, reason |
| `mudi-volte sms` | SMS to the SIM, newest first |
| `mudi-volte phone list` | Phone accounts, online or not |
| `mudi-volte phone show NAME` | QR code and settings of a phone |
| `mudi-volte phone add NAME` / `del NAME` | Add or remove a phone |
| `mudi-volte phone ext NAME NUMBER` | Give a phone another short number (`-` removes it) |
| `mudi-volte push` / `push login NAME` / `push off` | Pushes to sleeping phones: state, set the linphone.org account (asks the password), turn off |
| `mudi-volte logs` / `logs -f` | Service log: last lines / follow |
| `mudi-volte restart` | Restart the service |
| `mudi-volte report` | A report for an issue: versions, modem mode, network, status and log, with numbers, IMSI, IMEI and tokens masked |
| `mudi-volte uninstall` | Remove everything and give VoLTE back to the modem |

The web page (Applications > Calls & SMS in the GL admin panel, the same in
LuCI > Services > Calls & SMS) shows the same: status, missed calls, SMS, phones
with their QR codes, settings and the log. A call that reached the router but that no phone answered
(none was connected, nobody picked up, the caller hung up first, the line was
busy) goes to the list of missed calls with the full number, so that you can
call back; `mudi-volte missed clear` or the button on the web page empties
it.

<table>
  <tr>
    <td align="center"><a href="docs/screenshots/web-gl-status.png"><img src="docs/screenshots/web-gl-status.png" width="400" alt="Calls & SMS in the GL admin panel: status, missed calls and SMS"></a><br><sub>GL admin panel: status, missed calls, SMS</sub></td>
    <td align="center"><a href="docs/screenshots/web-gl-phones.png"><img src="docs/screenshots/web-gl-phones.png" width="400" alt="Calls & SMS in the GL admin panel: phones, pushes and settings"></a><br><sub>Phones, pushes and settings</sub></td>
    <td align="center"><a href="docs/screenshots/web-luci.png"><img src="docs/screenshots/web-luci.png" width="360" alt="Calls & SMS in LuCI"></a><br><sub>The same page in LuCI</sub></td>
  </tr>
</table>

The numbers and messages in these pictures are made up. Settings live in
`/etc/config/mudi-volte`. Change them on the web page, or with `uci` followed
by `mudi-volte restart`:

```sh
# Ring the phones only for these callers, decline everyone else:
uci set mudi-volte.main.incoming=allow
uci add_list mudi-volte.main.allow='+447700900123'
# Outgoing calls only to the UK and France (the default '*' allows any number):
uci set mudi-volte.main.dial='+44 +33'
uci commit mudi-volte && mudi-volte restart
```

## When something does not work

For an issue, attach the output of `mudi-volte report`: it holds what is
needed to look into a problem (package and firmware versions, the modem's
mode, MCC/MNC, the radio, the status and the end of the log) and masks phone
numbers, the IMSI, the IMEI, push tokens and the names of the phones. Read it
before you paste it.

- **`mudi-volte status` says "connecting" for more than 5 minutes.** Look at
  `mudi-volte logs`. `403` or `401` again and again means that the operator does
  not allow VoLTE for this SIM or this device, or does not take the router's
  own IMS client. Try the modem's own voice stack then (see
  [The modem's own voice stack](#the-modems-own-voice-stack-experimental)):
  there the modem registers as a phone does. If the IMS APN of the operator is
  not called `ims`, set it: `uci set mudi-volte.main.ims_apn=APN` (see
  [Settings for an operator](#settings-for-an-operator)).
- **The log says "no rmnet_data\* IMS interface with an IPv4 address" or
  "with an IPv6 address".** The operator's IMS connection did not come up
  with an address the service can use. Some operators give it IPv6 only;
  the service uses IPv6 by itself when there is no IPv4. Should the log show
  both families failing, `uci set mudi-volte.main.ims_family=ipv6`, then
  `uci commit mudi-volte && mudi-volte restart`, and attach `mudi-volte logs`
  to an issue. A family the connection does not have is no failure of the
  network: the status then says to set `ims_family` back to `auto`, and the
  service does not restart the modem's radio for it.
- **A call out ends at once.** When the operator refuses it, `mudi-volte logs`
  has a line "call refused by the network" with the reason the operator gives,
  for example `Q.850;cause=21;text="Call rejected"`. Try another number: when
  only some are refused, look at the balance of a prepaid SIM and at whether
  calls abroad are allowed on it.
- **Callers hear voicemail.** No phone is connected, or the router has no 4G at
  the moment: calls cannot reach it over 3G. The service brings the modem back
  to 4G by itself when it can.
- **The phone cannot register.** It is on the guest Wi-Fi, or its password
  differs from `mudi-volte phone show NAME`.
- **Linphone cannot download the configuration from the QR code.** The phone is
  not on the router's Wi-Fi, the code was used already or is older than 15
  minutes, or the phone was removed or got a new password since the code was
  shown. Show the code again.
- **The phone shows "service unavailable" for a moment.** The router lost the
  IMS connection; the service restores it by itself, usually within a minute.
- **Setup stops with an error about the modem.** The modem refused one of the
  settings that calls need, or did not answer. Setup has put the modem's values
  back, left the service and the router's sleep settings alone and does not
  restart the router; the web page shows the same error. Run the setup again
  later.

## Settings for an operator

The service finds what it needs by itself. Should an operator need something
else, these options of `/etc/config/mudi-volte` set it (`uci set
mudi-volte.main.OPTION=VALUE`, lists with `uci add_list`, then `uci commit
mudi-volte && mudi-volte restart`); empty means automatic:

| Option | What it sets |
|---|---|
| `ims_apn` | The APN of the modem profile used for IMS (`ims`); the log says which profile was taken |
| `ims_profile` | The modem profile number of the IMS APN, instead of looking for it |
| `ims_family` | `ipv4` or `ipv6` for the IMS connection (`auto`) |
| `pcscf` (list) | P-CSCF addresses, in the order to try them |
| `pcscf_port` | The P-CSCF's unprotected port (5060) |
| `ipsec_offers` (list) | IPsec algorithms offered to the network, `integrity/encryption`: `hmac-md5-96` or `hmac-sha-1-96`, then `null`, `aes-cbc` or `des-ede3-cbc` (`hmac-md5-96/null`, the pair tested on a live network) |
| `net_codecs` (list) | Codecs offered to the network, in order: `AMR-WB`, `AMR`, `PCMA`, `PCMU` |
| `domain` | The IMS domain (derived from the IMSI) |
| `smsc` | The SMS centre (from the SIM) |
| `imei` | The IMEI the service gives the network (the modem's) |
| `ims_sms` | With `voice=builtin`: `1` lets the modem send SMS over IMS (off: over SGs, as with External VoLTE Stack) |

National numbers: with `country` set (setup sets it from the SIM), a number
dialled the national way goes out in the international format: `07700…` in
the UK, `01701…` in Germany, `912345678` in Chile, `8 912…` in Russia, Italian
numbers with their 0. Numbers of other lengths (service numbers) go as
dialled. The callers of `incoming=allow` match whether the network gives
them with the country code or without.

## Uninstall

```sh
mudi-volte uninstall
```

This gives the modem its own VoLTE settings back, restores the router's sleep
settings, removes the package with its settings and phones, and restarts the
router. `mudi-volte uninstall --keep-config` keeps the settings, so that the
phones work again after a reinstall without new QR codes.

**Without SSH**, remove the package in LuCI > System > Software (the Installed
tab, Remove next to `mudi-volte`); `opkg remove mudi-volte` does the same. The
removal gives the modem its own VoLTE settings back, puts the router's sleep
settings back and deletes the package's settings and phones, as
`mudi-volte uninstall` does, but it does not restart the router: restart it
yourself once the removal is done (LuCI > System > Reboot). Until then no calls
reach the SIM.

When the modem does not answer or refuses one of its settings, the removal
stops with an error and the phone line keeps working: try again later.
`opkg remove --force-remove mudi-volte` removes the package anyway, but leaves
the modem in External VoLTE mode, where no calls reach the SIM, and the
router's sleep mode off. It keeps `/etc/config/mudi-volte` and
`/etc/mudi-volte`: installing the package again brings the phone line back, and
`mudi-volte uninstall` then gives the modem its own VoLTE back.

Reinstalling the same version with `install.sh` (or `opkg install
--force-reinstall`), upgrading and downgrading keep the modem settings, the
phones and the data.

## GL firmware updates

A firmware update removes every package you installed yourself, this one too,
while the modem stays in External VoLTE mode: no calls reach the SIM until the
package is back. Update with Keep Settings on (GL admin panel > System >
Upgrade; on by default for the online upgrade): the package then installs
itself again when the new firmware first starts, from a copy it keeps on the
router, and needs no internet for it. Check `mudi-volte status` a few minutes
after the update. Should the package be missing, or when the update was made
with version 0.3.0 or older installed, run the installer again:

```sh
wget -qO- https://github.com/xarvel/MudiVoLTE/releases/latest/download/install.sh | sh
```

Keep Settings keeps `/etc/config/mudi-volte` and `/etc/mudi-volte`, so the
service comes back with the same phones, certificate and pushes, the phones
need no new QR codes, and `mudi-volte uninstall` still knows the modem's
settings from before the setup. The GL admin panel may offer to reinstall the
packages you had; that cannot bring this one back, because it is not in GL's
repository.

Without Keep Settings the phones and the saved modem settings are gone.
Installing the package again sets up a new line with new QR codes;
`mudi-volte uninstall` after that gives the modem its factory VoLTE settings
back instead.

A backup from LuCI > System > Backup / Flash Firmware (`sysupgrade -b` over
SSH) holds the same files, the phones' passwords and the router's keys among
them: keep it private.

## Encryption

Phones set up by QR code talk to the router over TLS, and the sound of their
calls goes as SRTP (AES in counter mode with HMAC-SHA1, keys exchanged inside
TLS). Someone else on your Wi-Fi, even one who knows its password, cannot read
the numbers, the messages or the calls. In Linphone the call shows as
encrypted with SRTP.

- The router makes its own certificate (`/etc/mudi-volte/tls.crt`): no public
  authority signs certificates for a home network address. Linphone cannot be
  told to trust one particular certificate, so the QR code turns off its check
  of server certificates. This protects against listening, not against someone
  on your Wi-Fi who actively poses as the router.
- Linphone keeps these settings for all its accounts: SRTP is required for
  every call, and server certificates are not checked. Use Linphone only for
  this router, or set it up by hand.
- The QR code link itself is plain HTTP, so set up a phone when no strangers
  are on your Wi-Fi. The link works once and for 15 minutes: one read off the
  Wi-Fi, or a photo of the code, cannot fetch the account later.
- The router's admin panel answers on plain HTTP as well. Open it as
  `https://192.168.8.1` and accept the browser's warning about the certificate:
  over `http://` its pages, the SMS page included, can be read off the Wi-Fi.
- Phones set up by hand on UDP still work, without encryption. To turn
  encryption off: `uci set mudi-volte.main.encryption=0; uci commit mudi-volte;
  /etc/init.d/mudi-volte restart`, then scan the QR codes again.
- Once every phone is set up by QR code, close the unencrypted ports: turn
  off "SIP without encryption" on the web page, or `uci set
  mudi-volte.main.plain=0; uci commit mudi-volte; mudi-volte restart`. Then
  nothing a phone signs can be read off the Wi-Fi at all.
- Between the router and the operator nothing changes: the signalling has IPsec
  integrity protection and the radio link is encrypted, as on any VoLTE phone.
  Calls to ordinary numbers are never encrypted end to end.

## Phones in the background

iOS stops Linphone soon after it leaves the screen, and Android may stop it
too: a battery saver, or the phone maker's own power management, can kill its
background service. Then only a push from the app's makers (Belledonne
Communications, through Apple or Google) can wake it for a call. The router
asks their server, subscribe.linphone.org, to send that push: when a call comes
and a phone has no live connection, the router sends a push that names the
call, Linphone wakes up and signs in again within a few seconds, and the router
hands it the call right away. Measured: an incoming call rang on a locked
iPhone 1.8 seconds after it reached the router.

On Android, Linphone normally keeps running (the QR code turns on its
background service) and keeps its connection, so calls ring at once and no push
goes out; the push covers the times when the service has been stopped.

The router never closes a signed-in phone's connection for being silent. A
device on the Wi-Fi without a password cannot crowd the phones out with
connections either: the router takes at most 8 from one address and 128 in
all, keeps the last 32 for addresses a phone has signed in from, and closes a
connection on which nobody signs in within 30 seconds.

To turn it on, create a free account at
[subscribe.linphone.org](https://subscribe.linphone.org) and enter its login and
password on the web page (Applications > Calls & SMS > Push notifications; in
LuCI under Settings), or on the router:

```sh
mudi-volte push login NAME     # asks the password; the service restarts
mudi-volte push                # the account and the phones that can be woken
```

- The router learns a phone's push token when its Linphone signs in, so a phone
  can be woken once it has signed in at least once with this version. The token
  survives restarts (`/etc/mudi-volte/push.json`).
- An SMS wakes a sleeping phone too, with one push per SMS. A phone that is out
  of reach then gets the SMS when it next signs in, for up to 7 days.
- Only the phone's push token and a random call or message ID leave the router,
  not the caller's number or the text. The account signs the requests; the router keeps its password
  in `/etc/config/mudi-volte`, like the phones' passwords.
- If iOS has unloaded Linphone, the first push only starts it (Linphone shows a
  call from "unknown" for a moment); the router pushes once more after 3
  seconds, and the call comes with that one.
- If the caller hangs up, or another phone answers, before the phone wakes, the
  call shows as missed in Linphone.
- A push reaches a phone anywhere, the router only on its Wi-Fi or over
  Tailscale (see [Calls away from home](#calls-away-from-home)). An iPhone away
  from both shows the incoming call for about 20 seconds but cannot answer it.
- The push service is Belledonne's free service without guarantees; if it does
  not answer, iPhones get calls only while Linphone is open, as without an
  account, and Android phones only while Linphone's service runs.

## Calls away from home

The Mudi reaches the internet through the mobile network, behind the operator's
shared address, so nothing on the internet can connect to it. The phones can
still use it from anywhere through a private network that both sides join
themselves. GL firmware ships with Tailscale:

1. GL admin panel > Applications > Tailscale: turn it on, log in, and turn on
   "Allow Remote Access LAN".
2. In the Tailscale admin console, approve the route of the router's network
   (192.168.8.0/24 by default) and turn off key expiry for the router.
3. Install Tailscale on the phones, log in to the same network and keep the VPN
   on.

The phones then reach the router at the same address as at home: the QR code,
the encryption and the pushes stay as they are. The sound is as good as the path
Tailscale finds; when both ends are behind mobile networks it may go through a
relay, with more delay.

## The modem's own voice stack (experimental)

By default the router is the IMS client (External VoLTE Stack, see
[How it works](#how-it-works)). There is a second way, for operators where
that registration does not go through, or to try the modem's own handling of
the network: `voice=builtin`. The modem then registers with IMS itself and
carries the calls as it would in a phone; the service answers, places and
ends them with AT commands and moves the sound between the modem's audio
processor and the phones. The phones, encryption, pushes and SMS stay as they
are.

```sh
mudi-volte mode builtin    # gives the modem its own VoLTE; the router restarts
mudi-volte mode external   # back to External VoLTE Stack; one more restart
```

The same switch is on the web pages (Mode of the line) and, with MudiScreen,
on the router's touchscreen (the page of the phone line). When the modem does
not take the settings, the line stays in the mode it was in.

This mode needs a kernel module, `mudi_voicemem`, built for the exact kernel
of the GL firmware ([Build from source](#build-from-source)); the service loads
it by itself. The package carries the module for GL firmware 4.10.4 (kernel
5.15.170-perf) and knows the modem firmware of the RG650V-EU it was tested
with. Before it changes anything in the modem, `mudi-volte setup` checks the
module against the running kernel, the modem firmware and the parts of the
package, and stops with the reason when one does not fit; the router is then
not restarted. After a GL firmware update with another kernel the module has
to be built again.

The modem sends SMS over SGs in this mode, as with External VoLTE Stack: with
its own SMS over IMS on, an operator without it refuses every outgoing SMS
(`+CMS ERROR: 350`). `uci set mudi-volte.main.ims_sms=1` leaves SMS over IMS
on.

**Tested:** GL firmware 4.10.4 with the RG650V-EU and one European operator:
incoming and outgoing calls with AMR-WB and AMR-NB, hanging up from either
side, rejecting a call while it rings, DTMF, SMS both ways. Not tested: calls longer than a
few minutes, a change of codec in the middle of a call, other firmware.

What differs from External VoLTE Stack:

- An answered call connects about 2.5 s after the phone picks up: the audio
  path is opened at that moment.
- A rejected call shows "busy" to the caller: the modem ends it without a
  reason.
- A second caller during a call hears "busy" and shows up among the missed
  calls, as with External VoLTE Stack. Turning that call away uses a modem
  command not tested on a live network yet.
- If the network changes the codec in the middle of a call, the sound of that
  call is likely to stop; the log says "dsp: call codec".
- If the audio processor does not confirm that it let go of a call's memory,
  the service takes no more calls until the router restarts, and says so in
  `mudi-volte status`.

## Known limitations

- One call at a time, a call between phones included. A second incoming call
  gets "busy".
- One phone line: the SIM in slot 1. A second SIM or the eSIM can be active at
  the same time, but its calls do not reach the phones. Keep the internet on
  SIM 1: if you move it to the other SIM (SIM Card Switch in the GL admin
  panel), the line stays up but calls get short dropouts (in a test, 0.25-0.4 s
  about every 2.4 s), probably because the modem shares its radio between the
  SIMs. Automatic switching (SIM Failover) has not been tested.
- No voice over 5G standalone (VoNR) is tested. The line needs LTE; 5G NSA is
  fine, since calls go over its LTE anchor. On a 5G SA cell the service now
  describes the cell to the network as an NR cell instead of stopping, but we
  have no such network to test it on. Should the line not come up there, run
  `mudi-volte setup --lte-only`: it turns 5G standalone (and 3G) off in the
  modem. With `voice=builtin` setup ignores that option; turn SA off with
  `AT+QNWPREFCFG="nr5g_disable_mode",1` there (the AT Command tool in the GL
  admin panel, SIM 1).
- On iPhone, incoming calls in the background need the push account (see
  [Phones in the background](#phones-in-the-background)), and so do SMS. An iPhone set up on UDP cannot be woken
  while its last registration lasts (up to an hour): the router cannot tell it
  from a live one; set it up by QR code.
- Phones on UDP (set up by hand, or before encryption came) call without
  encryption, and the TLS certificate is not checked by Linphone (see
  [Encryption](#encryption)).
- SMS go to the phones and back as plain text: no MMS, no pictures, no group
  messages.
- The page in the GL admin panel relies on how firmware 4.x loads its own
  pages; a firmware update may change that. The LuCI page and the command line
  do not depend on it.
- A GL firmware update removes the package. With Keep Settings it installs
  itself again; without, install it by hand (see
  [GL firmware updates](#gl-firmware-updates)). Until then the modem stays in
  External VoLTE mode and calls are not answered.
- Emergency calls are not guaranteed to work. No video, no conference calls.

## How it works

The RG650V has a mode that Quectel calls "External VoLTE Stack": the modem
switches off its own IMS client and hands the SIM and the operator's IMS
connection to the host. `mudi-imsd`, the daemon in this package, is that client.
It authenticates with the SIM (IMS AKA), registers with the operator over IPsec,
answers and places calls (SIP, AMR-WB, AMR and G.711) and bridges them to the
phones on the router's Wi-Fi (SIP, G.722 and G.711).

```
 Linphone ──── Wi-Fi: SIP, RTP ────> mudi-imsd ──── IMS: SIP over IPsec, RTP ────> operator
                                   (on the router)
                                         │ AT commands: SIM authentication, modem settings
                                   Quectel RG650V in External VoLTE mode
```

Before an outgoing call is answered, the network's tones and announcements
("the number is not available") reach the phone when the network allows
them (`P-Early-Media`, RFC 5009); the phone's microphone reaches the network
only once the callee answers. Without such early media the phone plays its
own ringback.

SMS take another way: the operator delivers them to the modem, and GL's SMS
daemon (smsd) stores each one on the router. `mudi-imsd` passes new ones to the
phones as SIP MESSAGE, from the sender's number; a phone's message to a number
goes back out as a file in smsd's outgoing queue, the way the GL admin panel
sends SMS.

A phone whose Linphone sleeps (an iPhone in the background, an Android phone
whose Linphone service was stopped) has no connection to the router. For it,
`mudi-imsd` sends a push through Belledonne's FlexiAPI (signed with HTTP
Digest by the linphone.org account) with a Call-ID of its own, waits for the
phone to sign in again and sends it the INVITE with that Call-ID, which
Linphone matches with the call it was woken for.

The connection to the operator's IMS is a data call of its own, next to the
one for the internet. `mudi-dsi-helper`, a small program in this package,
places it directly through the firmware's `libdsi_netctrl.so` API. No interactive
test tool or terminal is involved. The helper checks that the library loads and
exports the required functions, then checks the result of each call. A broken
installation, or a call that fails on the router rather than in the network,
is reported without restarting the modem's radio. This path has been tested
on GL firmware 4.10.0 and 4.10.2; other versions still need device
validation. The connection is IPv4 where the operator gives it IPv4, and IPv6
for an IMS APN that is IPv6 only: signalling, IPsec and voice then run over
IPv6. IPv6 is tested only against the test suite so far, not on a live
network; reports are welcome.

During setup, `mudi-volte setup` switches the modem to this mode and makes
voice IMS-only, so that the network never moves a call to 3G, where the modem
has no voice. It also turns off the router's sleep mode: GL's power saving
puts the router to sleep when no device has been connected for 15 minutes,
and a phone line has to stay awake. Uninstall restores both.

The protocol details (modem modes, AT commands, IMS registration, calls, media)
are in [docs/PROTOCOLS.md](docs/PROTOCOLS.md).

## Build from source

The build runs on Debian 13 (trixie) on arm64; a Raspberry Pi 4 or 5 works.
Other systems were not tried. You need `gcc`, `make`, `curl`, `file` and
`python3` from Debian, and Go 1.24 or newer: Go fetches the exact toolchain
version by itself (that needs internet access). For development on macOS or
another system, `go vet` and `go test` work in `volte/` and `src/imsd/` too;
the few checks that need Linux (the data call through `mudi-dsi-helper` built
against a stand-in for the firmware's library, TCP keep-alive) are skipped
there. The tests of `mudi-dsi-helper` itself need Linux too.

```sh
git clone https://github.com/xarvel/MudiVoLTE
cd MudiVoLTE
scripts/build-static.sh   # the first run also builds the toolchain; tests; build/static/
package/build.sh          # dist/: the .ipk, install.sh and SHA256SUMS
```

`build-static.sh` builds `mudi-imsd` as a fully static binary with musl and
the AMR codecs inside, and `mudi-dsi-helper` linked against musl the dynamic
way: it has to load a library of the firmware. To install your own build, copy
`dist/install.sh` and the `.ipk` to the router as in "No internet on the
router" above.

For `voice=builtin` the package also needs the kernel module. Build it before
`package/build.sh`, with the router's kernel configuration:

```sh
ssh root@192.168.8.1 'zcat /proc/config.gz' > e5800.config
scripts/build-kmod.sh e5800.config   # build/static/mudi_voicemem.ko
```

It needs clang, lld and llvm (Debian: `clang lld llvm flex bison bc
libelf-dev libssl-dev`) and fetches the kernel sources the first time. `scripts/build-imsd.sh` is a quicker build without the codec,
for development: its network side offers only G.711.

| Directory | Contents |
|---|---|
| `package/` | The OpenWrt package: `mudi-volte` command, procd service, pages for the GL admin panel and LuCI, firewall rule, installer; `package/tests/run.sh` tests both pages |
| `src/imsd/` | The daemon `mudi-imsd` (Go) |
| `src/dsi-helper/` | `mudi-dsi-helper` (C): places the data call to the operator's IMS through the firmware's library; `tests/helper.test.py` runs it against a stand-in for that library |
| `src/imsd/dspvoice/` | The modem's voice stack (`voice=builtin`): the voice graph in the modem's audio processor, the PCM stream, the modem's call list |
| `src/diag-helper/` | `mudi-diag-helper` (C): reads the codec and frame timing of the modem's call from its diagnostic messages |
| `src/kmod/` | `mudi_voicemem`, the kernel module that lends audio memory to the modem (GPL-2.0) |
| `volte/` | The VoLTE client library under the daemon: IMS AKA, IPsec, registration, calls, media, SMS ([volte/README.md](volte/README.md)) |
| `scripts/` | Build scripts; `scripts/extvolte/` has tools that read packet captures |
| `docs/` | `PROTOCOLS.md`, the RFC that the AMR payload code follows and the Bitcoin QR code |

## Contributing

Reports from other operators and firmware versions are the most useful thing
you can send; patches are welcome too. [CONTRIBUTING.md](CONTRIBUTING.md)
says how to build, test and sign off a change, and
[SECURITY.md](SECURITY.md) how to report a security problem privately.
Comments in the code cite "§N": sections of the author's engineering log,
which is not published; [docs/PROTOCOLS.md](docs/PROTOCOLS.md) is the public
account of what was seen on the live network.

## Support

MudiVoLTE is a personal project. If it is useful to you, you can support its
development in Bitcoin:

**BTC:** `bc1qcentspekpn7vjfcsdgw05vy33vxu3878tmkr84`

![BTC QR code](docs/support-bitcoin.png)

## License

The source is available under the
[PolyForm Noncommercial License 1.0.0](LICENSE): use it, change it and pass it
on for any noncommercial purpose, keeping the license terms and the
`Required Notice` line of the [NOTICE](NOTICE) file with every copy. Commercial
use needs a separate license from the author, Arthur Valiullin
(<https://github.com/xarvel>).

The third-party components inside `mudi-imsd` keep their own licenses:
[package/THIRD_PARTY.md](package/THIRD_PARTY.md) lists them, and
`package/licenses/` holds the texts.

---
name: Bug report
about: Something does not work on your router
title: ''
labels: ''
assignees: ''
---

<!-- For a security problem do not open an issue: see SECURITY.md. -->

**Router and firmware**
Model (GL-E5800?), GL firmware version, and the output of `mudi-volte version`.

**SIM**
Country and, if you like, the operator. Does the SIM have VoLTE on an ordinary phone?

**Phone**
Linphone version and the platform (Android, iOS, desktop), or another SIP app. Set up by QR code or by hand?

**What happened**
What you did, what happened, what you expected.

**Report**
Paste the output of `mudi-volte report` (it masks numbers, the IMSI, the IMEI,
tokens and phone names; read it before you paste it):
```
# mudi-volte report
(paste here)
```
Never paste the IMSI, the IMEI or push tokens.

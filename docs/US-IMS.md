# IMS field tests on US networks

These results cover one Mudi 7 (GL-E5800, RG650V-EU, firmware 4.10.0)
using SIM 1 and the External VoLTE Stack. Both builds start from v0.4.3.
The `0.4.3+local2` build includes all `local1` fixes. The test package was
built with `MUDI_NO_BUILTIN=1`.

## IPsec settings

The package keeps the upstream defaults. To reproduce the tests, set the
`ipsec_offers` list in the existing `config voip 'main'` section of
`/etc/config/mudi-volte` to these two entries and restart the service.

```uci
list ipsec_offers 'hmac-sha-1-96/aes-cbc'
list ipsec_offers 'hmac-sha-1-96/null'
```

**The second entry allows the network to select integrity protection without
IPsec encryption.** Keep only the first entry if you require encrypted IMS
signaling. Registration can then fail on a network that requires `null`.
These settings apply to SIP signaling between the router and the P-CSCF.
They do not determine how call audio is protected.

## Results

| Network | Build | Observed behavior |
| --- | --- | --- |
| T-Mobile US, 5G SA n41 | local1 | IMS registration succeeded. The network returned 494 (Security Agreement Required) to both SUBSCRIBE and INVITE. |
| T-Mobile US, 5G SA n41 | local2 | The network selected AES-CBC and accepted registration and the registration event subscription. An outgoing call connected. An incoming call reached Linphone on an iPhone with the app in the foreground. |
| Verizon, LTE B5 | local1 | Registration succeeded with `null`. An AES-only offer received 494. With the registered session, SUBSCRIBE and INVITE received 403. |

Verizon was not retested with `local2`. AT&T was not tested. The incoming
call test required an active SIP connection to the router. This branch does
not add an iOS push service.

## What changed

- When the modem reports NR but no EPS registration, check `AT+C5GREG?`
  for standalone 5G registration.
- If the IMS interface has a different IPv6 address in the same /64, add
  the modem-assigned address as a temporary /128 for the session. Keep
  the SLAAC address and respect a manual address override.
- If the normal ISIM read fails, try a UICC logical channel before
  deriving identities from the IMSI.
- Select only IPsec algorithm pairs the client offered. Preserve the full
  server list for verification.
- In `local2`, send the negotiated `Security-Verify` on subsequent protected
  requests, including SUBSCRIBE and INVITE. Keep the list scoped to the
  connection. Leave REGISTER handling in the registration client and avoid
  adding new requirements to ACK and CANCEL.

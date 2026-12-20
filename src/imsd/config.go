package main

// JSON config of the daemon. The defaults suit any operator: the interface,
// the P-CSCF and the IMS PDN profile are discovered on the device (§88:
// CGCONTRDP, CGDCONT); a field in the file overrides the default. The
// mudi-volte package builds this file from UCI (/etc/config/mudi-volte) when
// the service starts.

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/xarvel/MudiVoLTE/volte/reg"
)

type Config struct {
	Mode        string     `json:"mode"`         // check | register-once | daemon | service | sip-test
	Interface   string     `json:"interface"`    // rmnet_data1 | auto
	Allow       []string   `json:"allow"`        // allow-list for incoming calls (E.164); empty = reject everyone
	IncomingAll bool       `json:"incoming_all"` // S7: accept incoming calls from everyone (no allow-list needed)
	SIP         *SIPConfig `json:"sip"`          // S7: SIP bridge for the phones in the LAN; nil = off
	// MaxCallSec, RecordDir and PlayFile are for development without phones
	// (modes daemon and register-once); the package never writes them, and
	// RecordDir and PlayFile do nothing while the sip block is present, as in
	// the service (see package/README.md, "The daemon's own configuration").
	MaxCallSec  int        `json:"max_call_sec"` // >0: hang up every call after N seconds
	RecordDir   string     `json:"record_dir"`   // S4: directory for WAV recordings of the calls answered without the bridge; empty = none
	PlayFile    string     `json:"play_file"`    // S4: WAV (8 or 16 kHz mono PCM16) played into such a call; empty = silence
	SMSInbox    string     `json:"sms_inbox"`    // incoming SMS over IMS (JSON lines, 0600); empty = /root/imsd/sms-inbox.jsonl
	SMS         *SMSConfig `json:"sms"`          // SMS to and from the phones (needs sip); nil = off
	MissedCalls string     `json:"missed_calls"` // incoming calls that no phone answered (JSON lines, 0600); empty = not recorded
	LocalIPv4   string     `json:"local_ipv4"`   // "" | auto | address (IPv4 or IPv6, despite the name)
	IMSFamily   string     `json:"ims_family"`   // "" | auto: IPv4 when the PDN has it, else IPv6; ipv4 | ipv6: only that one
	PCSCF       []string   `json:"pcscf"`        // in the order of attempts; empty = auto (CGCONTRDP, §88)
	PCSCFPort   int        `json:"pcscf_port"`   // unprotected P-CSCF port, 5060
	IMEI        string     `json:"imei"`         // "" = auto (CGSN)
	Domain      string     `json:"domain"`       // "" = from the ISIM or derived from the IMSI (TS 23.003 §13)
	SMSC        string     `json:"smsc"`         // "" = from the SIM (EF_SMSP) or from the first incoming message
	Codecs      []string   `json:"codecs"`       // network codecs in order; empty = whatever is linked in
	// LooseInboundSrcPort: do not pin the P-CSCF source port in the inbound
	// IPsec policies (the misbehaving 192.0.2.20, §81–82). On by default.
	LooseInboundSrcPort *bool  `json:"loose_inbound_src_port"`
	LogLevel            string `json:"log_level"`
	LogFile             string `json:"log_file"`        // log to a file as well (rotated to .1); empty = stderr only
	LogFileMaxKB        int    `json:"log_file_max_kb"` // log file limit, KB; 0 = 1024
	// IPsecTool installs the security associations: "" or "netlink" through
	// the kernel's XFRM socket (the keys never pass through a command line),
	// "ip" through iproute2 as before, a fallback should netlink misbehave.
	IPsecTool string `json:"ipsec_tool"`

	// Service mode (S5): the daemon brings up the IMS PDN itself and watches it.
	IMSProfile int    `json:"ims_profile"` // IMS APN profile (cid); 0 = find APN ims_apn in CGDCONT, else 2
	IMSAPN     string `json:"ims_apn"`     // the APN of the IMS profile to look for; "" = ims
	// IPsecOffers are the ipsec-3gpp algorithm pairs offered in
	// Security-Client, "alg/ealg" ("hmac-md5-96/null"); empty = that one
	// pair, the one tested on a live network.
	IPsecOffers []string `json:"ipsec_offers"`
	// IMSSMS: voice=builtin leaves the modem's SMS over IMS on. Off by default:
	// the modem then sends SMS over SGs, as with External VoLTE Stack; a
	// network without SMS over IMS refuses them otherwise (+CMS ERROR: 350).
	IMSSMS      bool   `json:"ims_sms"`
	Voice       string `json:"voice"`        // "" = this daemon's IMS stack; builtin = the modem's own voice stack
	DiagHelper  string `json:"diag_helper"`  // builtin: the program that reads the modem's voice messages; empty = /usr/sbin/mudi-diag-helper
	VoiceModule string `json:"voice_module"` // builtin: kernel module loaded when /dev/mudi-voicemem is missing; empty = /usr/lib/mudi-volte/mudi_voicemem.ko
	DSIHelper   string `json:"dsi_helper"`   // the program that places the data call; empty = /usr/sbin/mudi-dsi-helper
	StateFile   string `json:"state_file"`   // state for mudi-volte status; empty = /var/run/mudi-volte/state.json
	PhonesFile  string `json:"phones_file"`  // phone registrations across restarts; empty = /var/run/mudi-volte/phones.json
	PushFile    string `json:"push_file"`    // phones' push parameters (lan_push.go); empty = /etc/mudi-volte/push.json
}

func defaultConfig() *Config {
	return &Config{
		Mode:      "check",
		Interface: "auto",
		PCSCFPort: 5060,
	}
}

func (c *Config) stateFile() string {
	if c.StateFile != "" {
		return c.StateFile
	}
	return "/var/run/mudi-volte/state.json"
}

func (c *Config) smsInbox() string {
	if c.SMSInbox != "" {
		return c.SMSInbox
	}
	return "/root/imsd/sms-inbox.jsonl"
}

func (c *Config) phonesFile() string {
	if c.PhonesFile != "" {
		return c.PhonesFile
	}
	return "/var/run/mudi-volte/phones.json"
}

func (c *Config) pushFile() string {
	if c.PushFile != "" {
		return c.PushFile
	}
	return "/etc/mudi-volte/push.json"
}

func (c *Config) dsiHelper() string {
	if c.DSIHelper != "" {
		return c.DSIHelper
	}
	return "/usr/sbin/" + helperProgram
}

// checkIMSProfile checks ims_profile: 0 to find it, else a profile number the
// DSI library can take (it keeps one byte of it).
func (c *Config) checkIMSProfile() error {
	if p := c.IMSProfile; p < 0 || p > 255 {
		return fmt.Errorf("ims_profile %d is not a modem profile number (1 to 255, or 0 to find it)", p)
	}
	return nil
}

// ipsecOffers turns ipsec_offers into the pairs for Security-Client.
func (c *Config) ipsecOffers() ([]reg.Offer, error) {
	var out []reg.Offer
	for _, o := range c.IPsecOffers {
		alg, ealg, ok := strings.Cut(strings.TrimSpace(o), "/")
		if !ok {
			ealg = "null"
		}
		alg, ealg = strings.TrimSpace(alg), strings.TrimSpace(ealg)
		if alg != "hmac-md5-96" && alg != "hmac-sha-1-96" {
			return nil, fmt.Errorf("ipsec_offers %q: the integrity algorithm is none of hmac-md5-96, hmac-sha-1-96", o)
		}
		if ealg != "null" && ealg != "aes-cbc" && ealg != "des-ede3-cbc" {
			return nil, fmt.Errorf("ipsec_offers %q: the encryption is none of null, aes-cbc, des-ede3-cbc", o)
		}
		out = append(out, reg.Offer{Alg: alg, Ealg: ealg})
	}
	return out, nil
}

// imsAPN is the APN the IMS profile is found by.
func (c *Config) imsAPN() string {
	if a := strings.TrimSpace(c.IMSAPN); a != "" {
		return a
	}
	return "ims"
}

func loadConfig(path string) (*Config, error) {
	cfg := defaultConfig()
	if path == "" {
		return cfg, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if err := json.Unmarshal(b, cfg); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return cfg, nil
}

func (c *Config) looseSrcPort() bool { return c.LooseInboundSrcPort == nil || *c.LooseInboundSrcPort }

// pcscfIPs returns the P-CSCF list from the config (no "auto" logic: empty → nil).
// imsFamilies is the order in which the address families of the IMS PDN
// are tried: false is IPv4, true IPv6.
func (c *Config) imsFamilies() ([]bool, error) {
	switch c.IMSFamily {
	case "", "auto":
		return []bool{false, true}, nil
	case "ipv4":
		return []bool{false}, nil
	case "ipv6":
		return []bool{true}, nil
	}
	return nil, fmt.Errorf("ims_family %q is none of auto, ipv4, ipv6", c.IMSFamily)
}

// localIP is the address of local_ipv4, nil for none or auto.
func (c *Config) localIP() (net.IP, error) {
	if c.LocalIPv4 == "" || c.LocalIPv4 == "auto" {
		return nil, nil
	}
	ip := net.ParseIP(c.LocalIPv4)
	if ip == nil {
		return nil, fmt.Errorf("local_ipv4 %q is not an address", c.LocalIPv4)
	}
	if ip4 := ip.To4(); ip4 != nil {
		return ip4, nil
	}
	return ip, nil
}

func (c *Config) pcscfIPs() []net.IP {
	var ips []net.IP
	for _, s := range c.PCSCF {
		if ip := net.ParseIP(s); ip != nil {
			ips = append(ips, ip)
		}
	}
	return ips
}

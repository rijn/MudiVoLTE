package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/damonto/wwan-go/sim"
	"github.com/damonto/wwan-go/sim/command"
)

// TS 27.007 8.45-47. Keep SIM1 pinned in each transaction. Let the
// modem manage the channel bits. Never log or replay a command.
type isimChannel struct {
	link *ATLink
	sid  int
}

func (c *isimChannel) run(ctx context.Context, cmd string) (string, error) {
	out, err := c.link.Run(ctx, "AT+QUIMSUB=1;+QUIMSUB?;"+cmd)
	f, parseErr := atFields(out, "+QUIMSUB:")
	if err != nil || parseErr != nil || len(f) == 0 || f[0] != "1" || !strings.HasSuffix(strings.TrimSpace(out), "OK") || strings.Contains(out, "ERROR") {
		return "", errors.New("logical channel transaction failed")
	}
	return out, nil
}

func (c *isimChannel) Close() error {
	if c.sid == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	_, err := c.run(ctx, fmt.Sprintf("+CCHC=%d", c.sid))
	if err == nil {
		c.sid = 0
	}
	return err
}

func (c *isimChannel) Transmit(ctx context.Context, b []byte) ([]byte, error) {
	if c.sid <= 0 || len(b) < 4 || b[0] != 0 {
		return nil, errors.New("invalid channel or command")
	}
	switch b[1] {
	case 0xa4, 0xc0, 0xb0, 0xb2:
	default:
		return nil, errors.New("read only")
	}
	out, err := c.run(ctx, fmt.Sprintf("+CGLA=%d,%d,\"%X\"", c.sid, len(b)*2, b))
	if err != nil {
		return nil, err
	}
	f, err := atFields(out, "+CGLA:")
	if err != nil || len(f) != 2 {
		return nil, errors.New("invalid logical response")
	}
	n, _ := strconv.Atoi(f[0])
	data, err := hex.DecodeString(strings.Trim(f[1], "\""))
	if err != nil || len(data) < 2 || len(data)*2 != n {
		return nil, errors.New("invalid logical response length")
	}
	return data, nil
}

// Fall back only if the standard reader did not obtain all ISIM fields.
// Read the application's own identifiers and close the channel before use.
func channelIdentities(ctx context.Context, link *ATLink, reader *sim.Reader) (ids identities, err error) {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	apps, err := reader.ListApplications(ctx)
	if err != nil {
		return identities{}, errors.New("ISIM list failed")
	}
	var aid []byte
	for _, app := range apps {
		if bytes.HasPrefix(app.AID, []byte{0xa0, 0, 0, 0, 0x87, 0x10, 4}) {
			aid = app.AID
			break
		}
	}
	if len(aid) < 7 || len(aid) > 16 {
		return identities{}, errors.New("ISIM not present")
	}
	c := &isimChannel{link: link}
	out, err := c.run(ctx, fmt.Sprintf("+CCHO=\"%X\"", aid))
	if err != nil {
		return identities{}, errors.New("ISIM open failed")
	}
	for _, line := range strings.Split(out, "\n") {
		v := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "+CCHO:"))
		if sid, e := strconv.Atoi(v); e == nil && sid > 0 && sid <= 255 {
			c.sid = sid
			break
		}
	}
	if c.sid == 0 {
		return identities{}, errors.New("missing channel ID")
	}
	defer func() {
		if c.Close() != nil {
			ids = identities{}
			err = errors.New("ISIM close failed")
		}
	}()
	rd, err := sim.NewReader(c)
	if err != nil {
		return identities{}, errors.New("ISIM reader failed")
	}
	app := command.App{Reader: rd, AID: aid}
	private, e := app.Text(ctx, []byte{0x6f, 2})
	if e != nil {
		return identities{}, errors.New("ISIM private field unavailable")
	}
	domain, e := app.Text(ctx, []byte{0x6f, 3})
	if e != nil {
		return identities{}, errors.New("ISIM home domain unavailable")
	}
	public, e := app.FirstText(ctx, []byte{0x6f, 4})
	if e != nil {
		return identities{}, errors.New("ISIM public field unavailable")
	}
	if !validISIMField(private.String()) || !validISIMField(public.String()) || !validISIMField(domain.String()) {
		return identities{}, errors.New("ISIM fields invalid")
	}
	return identities{IMPI: private.String(), IMPU: public.String(), Domain: domain.String()}, nil
}

func validISIMField(v string) bool {
	return v != "" && !strings.ContainsAny(v, "\r\n\x00")
}

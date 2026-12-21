#!/usr/bin/env python3
"""`mudi-volte setup`, `modem builtin` and `status` with voice=builtin, on the
real CLI functions with a fake modem, uci and init script (as
lifecycle.test.py runs them).

voice=builtin needs the modem's own IMS client and voice: AT+QCFG="ims" 1,
AT+QCALLCFG="voice_disable" 2, voice_domain 3, ue_usage_setting 0
(docs/PROTOCOLS.md, "Modem operating modes", and §4.6). A new Mudi has its
voice off (ims 0, voice_disable 3), so the values from before setup are no
way to this mode.

    python3 package/tests/builtin_setup.test.py
"""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
SHELL = [shutil.which("busybox"), "ash"] if shutil.which("busybox") else ["/bin/sh"]
SOURCE = (ROOT / "package/files/usr/sbin/mudi-volte").read_text().split('\ncase "${1:-}" in\n', 1)[0]

STUBS = r'''
DATA=$SB/data
ORIG=$DATA/modem.orig
LPM_ORIG=$DATA/lpm.orig
SETUP_LOG=$SB/setup.log
SETUP_STATE=$SB/setup.state
INIT=init_stub
IMSD=imsd_stub
DSI_HELPER=helper_stub
mkdir -p "$DATA"
init_stub() { echo "init $*" >>"$SB/events"; }
imsd_stub() {
 echo "imsd $*" >>"$SB/events"
 if [ "$1" = builtin-check ]; then
  [ "${CHECK:-ok}" = ok ] && return 0
  echo "the kernel module /usr/lib/mudi-volte/mudi_voicemem.ko is built for kernel 5.15.170-perf, this router runs 5.15.180-perf (another GL firmware): voice=builtin needs the module built for this kernel" >&2
  return 1
 fi
 return 1
}
helper_stub() { :; }
check_device() { :; }
phone_users() { echo alpha; }
power_saving_off() { echo power_saving_off >>"$SB/events"; }
power_saving_restore() { echo power_saving_restore >>"$SB/events"; }
modem_reboot() { echo reboot >>"$SB/events"; }
modem_sync() { echo "AT+QEFSSYNC=0" >>"$SB/at"; }
radio_cycle() { echo radio_cycle >>"$SB/events"; }
wait_registered() { :; }
service_running() { return 1; }
ims_mode() { [ "${MODE:-1}" = none ] || echo "${MODE:-1}"; }
voice_disable() { echo "${VD:-2}"; }
mode_pref() { echo AUTO; }
voice_domain() { echo "${VDOM:-3}"; }
ue_usage() { echo "${UE:-0}"; }
at() { echo 001010000000000; }
at_set() {
 echo "$1" >>"$SB/at"
 case "$1" in *"${FAIL_AT:-not-a-command}"*) return 1 ;; esac
 return 0
}
uci() {
 echo "uci $*" >>"$SB/events"
 [ "$1" = -q ] && shift
 case "$1 $2" in
 'get mudi-volte.main.voice')
  if [ -e "$SB/voice" ]; then cat "$SB/voice"; else echo "${VOICE:-builtin}"; fi ;;
 'set mudi-volte.main.voice=builtin') echo builtin >"$SB/voice" ;;
 'delete mudi-volte.main.voice') : >"$SB/voice" ;;
 'get mudi-volte.main.country') echo 44 ;;
 'get mudi-volte.main.enabled') echo 1 ;;
 esac
}
'''

FACTORY = {"MODE": "0", "VD": "3", "VDOM": "3", "UE": "0"}   # a new Mudi: voice off
EXTERNAL = {"MODE": "2", "VD": "3", "VDOM": "1", "UE": "1"}  # after an External setup
OWN = {"MODE": "1", "VD": "2", "VDOM": "3", "UE": "0"}       # what voice=builtin needs


class BuiltinSetup(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="mudi-builtin-")
        self.addCleanup(self.tmp.cleanup)
        self.sb = Path(self.tmp.name)
        src = SOURCE.replace("/etc/init.d/gl_screen", "true").replace("/etc/init.d/mudi-screen", "true")
        src = src.replace("/etc/config/mudi-volte", str(self.sb / "config"))
        self.base = src + "\n" + STUBS

    def run_cli(self, command, **env):
        p = self.sb / "case.sh"
        p.write_text(self.base + "\n" + command + "\n")
        return subprocess.run(SHELL + [str(p)], env={**os.environ, "SB": str(self.sb), **env},
                              text=True, capture_output=True, timeout=20)

    def read(self, name):
        p = self.sb / name
        return p.read_text() if p.exists() else ""

    def orig(self, text):
        (self.sb / "data").mkdir(exist_ok=True)
        (self.sb / "data/modem.orig").write_text(text)

    def writes(self):
        return [w for w in self.read("at").splitlines() if not w.startswith("AT+QEFSSYNC")]

    def assertSwitched(self, r, *more):
        self.assertEqual(r.returncode, 0, r.stderr)
        at = self.writes()
        for w in ['AT+QCFG="ims",1', 'AT+QCALLCFG="voice_disable",2'] + list(more):
            self.assertIn(w, at, "the modem did not get its own voice: %r (stdout %r)" % (at, r.stdout.strip()))
        ev = self.read("events")
        for e in ["power_saving_off", "uci set mudi-volte.main.enabled=1", "init enable", "reboot"]:
            self.assertIn(e, ev, "%s missing: %r" % (e, ev.splitlines()))
        self.assertLess(ev.index("power_saving_off"), ev.index("reboot"))

    def test_new_mudi(self):
        r = self.run_cli("cmd_setup -y", **FACTORY)
        self.assertSwitched(r)
        # voice_domain and ue_usage are already as the mode needs them.
        self.assertEqual(len(self.writes()), 2, self.writes())
        self.assertIn("ims=0\nvoice_disable=3", self.read("data/modem.orig"),
                      "the values from before were not saved for an uninstall")

    def test_from_external_with_a_factory_backup(self):
        self.orig("ims=0\nvoice_disable=3\nmode_pref=AUTO\nvoice_domain=3\nue_usage=0\n")
        r = self.run_cli("cmd_setup -y", **EXTERNAL)
        self.assertSwitched(r, 'AT+QNWPREFCFG="voice_domain",3', 'AT+QNWPREFCFG="ue_usage_setting",0')
        self.assertIn("ims=0", self.read("data/modem.orig"), "the backup was overwritten")

    def test_from_external_without_a_backup(self):
        r = self.run_cli("cmd_setup -y", **EXTERNAL)
        self.assertSwitched(r)

    def test_modem_builtin_command(self):
        # `mudi-volte modem builtin` with voice=builtin switches the same
        # way and keeps the service; it is no uninstall.
        self.orig("ims=0\nvoice_disable=3\nmode_pref=AUTO\nvoice_domain=3\nue_usage=0\n")
        r = self.run_cli("cmd_modem builtin -y", **EXTERNAL)
        self.assertSwitched(r)
        self.assertNotIn("init disable", self.read("events"))

    def test_already_set(self):
        r = self.run_cli("cmd_setup -y", **OWN)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(self.writes(), [])
        ev = self.read("events")
        self.assertIn("init enable", ev)
        self.assertIn("init start", ev)
        self.assertIn("power_saving_off", ev)
        self.assertNotIn("reboot", ev)

    def test_silent_modem(self):
        r = self.run_cli("cmd_setup -y", MODE="none")
        self.assertNotEqual(r.returncode, 0, r.stdout)
        self.assertEqual(self.writes(), [])
        self.assertNotIn("init enable", self.read("events"))

    def test_refused_value_is_set_back(self):
        r = self.run_cli("cmd_setup -y", FAIL_AT='voice_disable",2', **FACTORY)
        self.assertNotEqual(r.returncode, 0)
        at = self.writes()
        self.assertEqual(at[-1], 'AT+QCFG="ims",0', "the ims value written was not set back: %r" % at)
        ev = self.read("events")
        self.assertNotIn("init enable", ev)
        self.assertNotIn("reboot", ev)
        self.assertNotIn("power_saving_off", ev)

    def test_cannot_run_here(self):
        # A module for another kernel (or an unknown modem firmware, or a
        # package without the builtin parts): setup stops before the modem
        # changes, so the router is not restarted into a mode without calls.
        for state in (FACTORY, EXTERNAL, OWN):
            with self.subTest(state=state):
                for f in ("at", "events"):
                    (self.sb / f).unlink(missing_ok=True)
                r = self.run_cli("cmd_setup -y", CHECK="fail", **state)
                self.assertNotEqual(r.returncode, 0, r.stdout)
                self.assertIn("voice=builtin cannot run on this router", r.stderr)
                self.assertIn("5.15.180-perf", r.stderr)
                self.assertIn("Nothing was changed", r.stderr)
                self.assertEqual(self.writes(), [])
                ev = self.read("events")
                for e in ("init enable", "init start", "reboot", "power_saving_off", "enabled=1"):
                    self.assertNotIn(e, ev)
                self.assertFalse((self.sb / "data/modem.orig").exists())

    def test_mode_switch(self):
        self.orig("ims=0\nvoice_disable=3\nmode_pref=AUTO\nvoice_domain=3\nue_usage=0\n")
        r = self.run_cli("cmd_mode; cmd_mode external -y", **OWN)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue(r.stdout.startswith("builtin\n"), r.stdout)
        self.assertEqual(self.writes(), ['AT+QCFG="ims",2', 'AT+QCALLCFG="voice_disable",3',
                                         'AT+QNWPREFCFG="ue_usage_setting",1', 'AT+QNWPREFCFG="voice_domain",1'])
        self.assertIn("reboot", self.read("events"))
        self.assertEqual(self.read("voice"), "")
        (self.sb / "at").unlink()
        r = self.run_cli("cmd_mode builtin -y; cmd_mode", **EXTERNAL)
        self.assertSwitched(r)
        self.assertTrue(r.stdout.endswith("builtin\n"), r.stdout)

    def test_failed_mode_switch_keeps_the_mode(self):
        for want, state, fail, kept in (("external", OWN, 'voice_domain",1', "builtin"),
                                        ("builtin", EXTERNAL, 'voice_disable",2', "")):
            with self.subTest(want=want):
                for f in ("at", "events"):
                    (self.sb / f).unlink(missing_ok=True)
                (self.sb / "voice").write_text(kept)
                r = self.run_cli("cmd_mode %s -y" % want, FAIL_AT=fail, **state)
                self.assertNotEqual(r.returncode, 0)
                self.assertEqual(self.read("voice").strip(), kept)
                self.assertNotIn("reboot", self.read("events"))
                # The web pages show the last line of stderr.
                self.assertIn("setup stopped", r.stderr.strip().splitlines()[-1])
                self.assertIn("stays in the", r.stdout)

    def test_mode_that_cannot_run_is_refused_at_once(self):
        (self.sb / "voice").write_text("")
        r = self.run_cli("cmd_mode builtin --detach", CHECK="fail", **EXTERNAL)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("5.15.180-perf", r.stderr)
        self.assertEqual((self.writes(), self.read("voice")), ([], ""))
        self.assertFalse((self.sb / "setup.state").exists(), "a background run was started")

    def test_status(self):
        r = self.run_cli("cmd_status", **FACTORY)
        self.assertIn("its own VoLTE is not on (IMS mode 0, voice_disable 3)", r.stdout)
        r = self.run_cli("cmd_status", **OWN)
        self.assertIn("Built-in VoLTE mode (voice=builtin)", r.stdout)
        r = self.run_cli("cmd_status", VOICE="external", **OWN)
        self.assertIn("calls cannot reach this router", r.stdout)


if __name__ == "__main__":
    unittest.main(verbosity=2)

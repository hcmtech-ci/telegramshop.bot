import ast
import hashlib
import importlib.util
import json
import pathlib
import os
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch, Mock

if os.name != "posix":
    raise unittest.SkipTest("HCM SSL service integration requires a POSIX host")

ROOT=pathlib.Path(__file__).resolve().parent
HELPER=ROOT/"hcm-ssl.py"
if not HELPER.exists(): HELPER=ROOT.parent/"hcm-ssl.py"
spec=importlib.util.spec_from_file_location("hcm_ssl",HELPER)
m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
NAMES=("admin.example.test","mini.example.test")

class Tests(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory()
        root=pathlib.Path(self.temp.name)
        self.ssl=root/"ssl"; self.ssl.mkdir()
        self.caddy=root/"Caddyfile"; self.caddy.write_bytes(m.caddyfile(NAMES))
        self.pair=self.ssl/"pair-0123456789abcdef01234567";self.pair.mkdir()
        self.patch=patch.multiple(m,SSL=self.ssl,CADDY=self.caddy,trusted=Mock())
        self.patch.start()
        self.addCleanup(self.patch.stop);self.addCleanup(self.temp.cleanup)
    def write(self,p,data,mode=0o600,gid=0):
        pathlib.Path(p).write_bytes(data);pathlib.Path(p).chmod(mode)
    def test_auto_matches_signed_setup(self):
        source=ROOT/"deploy__public-distribution__setup.py"
        if not source.exists(): source=ROOT.parent/"public-distribution"/"setup.py"
        f=next(n for n in ast.parse(source.read_bytes()).body if isinstance(n,ast.FunctionDef) and n.name=="caddyfile")
        ns={};exec(compile(ast.Module(body=[f],type_ignores=[]),"<fixture>","exec"),ns)
        self.assertEqual(m.caddyfile(NAMES),ns["caddyfile"](*NAMES).encode())
    def test_unknown_config_rejected(self):
        self.caddy.write_text("unmanaged")
        with self.assertRaises(m.Error): m.current(NAMES)
    def test_dns_config_and_separate_mini_routes(self):
        self.caddy.write_bytes(m.caddyfile(NAMES,self.pair))
        (self.ssl/"mode.json").write_text(json.dumps(dict(mode="dns",pair=self.pair.name,domains=list(NAMES))))
        self.assertEqual(m.current(NAMES),("dns",self.pair))
        self.assertEqual(self.caddy.read_text().count("    tls "),2)
        self.assertIn("respond 404",self.caddy.read_text())
    def test_activate_success(self):
        with patch.object(m,"atomic",side_effect=self.write),patch.object(m,"run",return_value=Mock(returncode=0)),patch.object(m,"local_https"):
            m.activate(NAMES,"dns",self.pair)
        self.assertEqual(m.current(NAMES),("dns",self.pair))
    def test_activate_rollback(self):
        with patch.object(m,"atomic",side_effect=self.write),patch.object(m,"run",return_value=Mock(returncode=0)),patch.object(m,"local_https",side_effect=m.Error("fixture")),patch.object(m.time,"sleep"):
            with self.assertRaises(m.Error):m.activate(NAMES,"dns",self.pair)
        self.assertEqual(m.current(NAMES),("auto",None))
        self.assertFalse((self.ssl/"mode.json").exists())
    def test_revocation_refuses_active_dns(self):
        with patch.object(m, "current", return_value=("dns", self.pair)), patch.object(m, "run") as run:
            with self.assertRaisesRegex(m.Error, "replacement"):
                m.revoke_inactive_dns(NAMES)
            run.assert_not_called()

    def test_revocation_checks_replacement_and_confirms(self):
        cert = self.ssl / "retired.pem"
        cert.touch()
        with patch.object(m, "current", return_value=("auto", None)), \
             patch.object(m, "lineage", return_value=(cert, None)), \
             patch.object(m, "require_backend"), patch.object(m, "local_https"), \
             patch.object(m, "disable_timer") as disable, patch.object(m, "run") as run, \
             patch.object(m, "prompt", side_effect=[False, True]):
            m.revoke_inactive_dns(NAMES)
            run.assert_not_called()
            m.revoke_inactive_dns(NAMES)
            disable.assert_called_once()
            self.assertEqual(run.call_args.args[0][-4:], ["revoke", "--cert-path", cert, "--delete-after-revoke"])

    def test_renew_skips_manual(self):
        with patch.object(m,"current",return_value=("manual",self.pair)),patch.object(m,"run") as run:
            m.renew(NAMES)
        run.assert_not_called()
    def test_certbot_args_isolate_state(self):
        args=m.certbot_args()
        self.assertIn(self.ssl/"acme",args)
        self.assertIn(self.ssl/"work",args)
        self.assertIn(self.ssl/"logs",args)
    def test_certificate_mismatch_rejected(self):
        cert=self.ssl/"fixture-cert.pem";key=self.ssl/"fixture-key.pem"
        cert.write_bytes(b"cert");key.write_bytes(b"key")
        def run(args,**kw):
            return Mock(stdout=b"a" if args[1]=="x509" else b"b",returncode=0)
        with patch.object(m,"atomic",side_effect=self.write),patch.object(m,"run",side_effect=run),patch.object(m.os,"chown"),patch.object(m.grp,"getgrnam",return_value=Mock(gr_gid=1000)):
            with self.assertRaisesRegex(m.Error,"do not match"):m.stage_pair(NAMES,cert,key)
    def test_auto_requires_https_and_restores_manual(self):
        state=self.ssl/"mode.json"
        state.write_text(json.dumps(dict(mode="manual",pair=self.pair.name,domains=list(NAMES))))
        old=state.read_bytes()
        self.caddy.write_bytes(m.caddyfile(NAMES,self.pair))
        after=Mock()
        with patch.object(m,"atomic",side_effect=self.write),patch.object(m,"run",return_value=Mock(returncode=0)),patch.object(m,"local_https",side_effect=m.Error("fixture")) as health,patch.object(m.time,"sleep"):
            with self.assertRaisesRegex(m.Error,"prior Caddyfile restored"):
                m.activate(NAMES,"auto",None,after_verify=after)
        self.assertEqual(health.call_count,60)
        self.assertEqual(m.current(NAMES),("manual",self.pair))
        self.assertEqual(state.read_bytes(),old)
        after.assert_not_called()

    def test_auto_success_waits_for_https_before_timer_change(self):
        after=Mock()
        with patch.object(m,"atomic",side_effect=self.write),patch.object(m,"run",return_value=Mock(returncode=0)),patch.object(m,"local_https",side_effect=[m.Error("pending"),None]) as health,patch.object(m.time,"sleep"):
            m.activate(NAMES,"auto",None,after_verify=after)
        self.assertEqual(health.call_count,2)
        after.assert_called_once()

    def test_keyboard_interrupt_restores_configuration(self):
        with patch.object(m,"atomic",side_effect=self.write),patch.object(m,"run",return_value=Mock(returncode=0)),patch.object(m,"local_https",side_effect=KeyboardInterrupt):
            with self.assertRaisesRegex(m.Error,"prior Caddyfile restored"):
                m.activate(NAMES,"dns",self.pair)
        self.assertEqual(m.current(NAMES),("auto",None))
        self.assertFalse((self.ssl/"Caddyfile.candidate").exists())

    def test_failed_timer_install_rolls_back_https(self):
        with patch.object(m,"atomic",side_effect=self.write),patch.object(m,"run",return_value=Mock(returncode=0)),patch.object(m,"local_https"),patch.object(m,"install_timer",side_effect=m.Error("timer failed")) as after:
            with self.assertRaisesRegex(m.Error,"timer failed"):
                m.activate(NAMES,"dns",self.pair,after_verify=after)
        self.assertEqual(m.current(NAMES),("auto",None))
        after.assert_called_once()

    def test_failed_service_rollback_reported(self):
        def command(args,**kwargs):
            if args[:2]==["systemctl","restart"] and kwargs.get("check") is False:
                return Mock(returncode=1)
            return Mock(returncode=0)
        with patch.object(m,"atomic",side_effect=self.write),patch.object(m,"run",side_effect=command),patch.object(m,"wait_https",side_effect=m.Error("fixture")):
            with self.assertRaisesRegex(m.Error,"service rollback failed"):
                m.activate(NAMES,"dns",self.pair)
        self.assertEqual(m.current(NAMES),("auto",None))

    def test_validation_failure_cleans_candidate(self):
        def command(args,**kwargs):
            if args[0]=="/usr/bin/caddy": raise m.Error("bad config")
            return Mock(returncode=0)
        with patch.object(m,"atomic",side_effect=self.write),patch.object(m,"run",side_effect=command):
            with self.assertRaisesRegex(m.Error,"bad config"):
                m.activate(NAMES,"dns",self.pair)
        self.assertFalse((self.ssl/"Caddyfile.candidate").exists())
        self.assertEqual(m.current(NAMES),("auto",None))

    def test_unhealthy_backend_refused(self):
        with patch.object(m,"run",return_value=Mock(returncode=7,stdout=b"000")):
            with self.assertRaisesRegex(m.Error,"backend is not healthy"):m.require_backend()

    def test_timer_partial_failure_restores_prior_state(self):
        calls=[]
        def command(args,**kwargs):
            calls.append(args)
            if args[1]=="is-enabled":return Mock(stdout=b"disabled\n",returncode=1)
            if args[1]=="is-active":return Mock(returncode=3)
            if args[1:3]==["enable","--now"]:raise m.Error("timer failed")
            return Mock(returncode=0)
        with patch.object(m,"run",side_effect=command):
            with self.assertRaisesRegex(m.Error,"timer failed"):m.change_timer(True)
        self.assertEqual(calls[-2:],[["systemctl","disable","hcm-ssl-renew.timer"],["systemctl","stop","hcm-ssl-renew.timer"]])

    def test_effective_systemd_dropin_refused(self):
        archive=self.ssl/"installer";archive.mkdir()
        unit=self.ssl/"hcm-https.service"
        unit.write_text("fixture")
        setup=b'HTTPS_UNIT="fixture"'
        (archive/"setup.py").write_bytes(setup)
        key=b"fixture-key"
        (archive/"release-public.pem").write_bytes(key)
        (archive/"manifest.json").write_text(json.dumps({"files":{"setup.py":hashlib.sha256(setup).hexdigest()}}))
        for extra in ("DropInPaths=/etc/systemd/system/service.d/override.conf","NeedDaemonReload=yes","FragmentPath=/run/systemd/system/hcm-https.service"):
            props={"FragmentPath":str(unit),"DropInPaths":"","NeedDaemonReload":"no"}
            k,v=extra.split("=",1);props[k]=v
            response="\n".join(k+"="+v for k,v in props.items()).encode()
            with self.subTest(extra=extra),patch.multiple(m,ARCHIVE=archive,CONFIG=self.ssl,UNIT=unit,UNIT_DIR=self.ssl,PIN=hashlib.sha256(key).hexdigest()),patch.object(m,"run",return_value=Mock(stdout=response,returncode=0)):
                with self.assertRaisesRegex(m.Error,"Effective HTTPS service differs"):m.verify_managed()

    def test_pending_listens_only_after_verified_certificate(self):
        self.caddy.write_bytes(m.PENDING_CADDYFILE)
        self.assertEqual(m.current(NAMES), ("pending", None))
        explicit = m.caddyfile(NAMES, self.pair, explicit=True).decode()
        self.assertIn("auto_https off", explicit)
        for name in NAMES:
            self.assertIn("https://" + name, explicit)
        self.assertIn("respond 404", explicit)

    def test_acme_failure_preserves_backend_and_pending_ingress(self):
        self.caddy.write_bytes(m.PENDING_CADDYFILE)
        with patch.object(m, "require_backend"), patch.object(m.shutil, "which", return_value="/usr/bin/socat"), \
             patch.object(m.Path, "is_file", return_value=True), \
             patch.object(m, "acme_command", side_effect=m.Error("challenge failed")), \
             patch.object(m, "activate") as activate, patch.object(m, "run") as system:
            with self.assertRaisesRegex(m.Error, "challenge failed"):
                m.issue_acme(NAMES)
        activate.assert_not_called()
        system.assert_not_called()
        self.assertEqual(self.caddy.read_bytes(), m.PENDING_CADDYFILE)

    def test_dns_acme_keeps_token_out_of_arguments(self):
        client = self.ssl / "acme.sh"
        client.touch()
        (self.ssl / "dnsapi").mkdir()
        (self.ssl / "dnsapi/dns_cf.sh").touch()
        token = "synthetic-cloudflare-token"
        with patch.multiple(m, ACME_CLIENTS=(client,)), \
             patch.object(m, "acme_paths", return_value=(self.ssl, self.ssl)), \
             patch.object(m, "run", return_value=Mock(returncode=0)) as runner:
            m.acme_command("--issue", "--dns", "dns_cf", cloudflare_token=token)
        args = runner.call_args.args[0]
        self.assertNotIn(token, args)
        self.assertEqual(runner.call_args.kwargs["env"]["CF_Token"], token)

    def test_acme_renewal_retries_deploy_even_when_ca_skips(self):
        with patch.object(m, "current", return_value=("acme", self.pair)), patch.object(m, "require_backend"), \
             patch.object(m, "acme_command", return_value=Mock(returncode=2)), \
             patch.object(m, "acme_snapshot", return_value=self.ssl / "next") as snapshot, \
             patch.object(m, "activate") as activate:
            m.renew(NAMES)
        snapshot.assert_called_once_with(NAMES, active=self.pair)
        activate.assert_called_once_with(NAMES, "acme", self.ssl / "next")

    def test_status_returns_failure_on_unhealthy_https(self):
        with patch.object(m,"run",return_value=Mock(stdout=b"active",returncode=0)),patch.object(m,"local_https",side_effect=m.Error("fixture")):
            with self.assertRaisesRegex(m.Error,"status unhealthy"):m.status(NAMES)

    @unittest.skipUnless(shutil.which("openssl"),"OpenSSL unavailable")
    def test_real_openssl_synthetic_chain_and_key(self):
        root=self.ssl
        def openssl(*args):
            subprocess.run(["openssl",*map(str,args)],check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        openssl("req","-x509","-newkey","rsa:2048","-nodes","-keyout",root/"ca.key","-out",root/"ca.pem",
                "-days","3","-subj","/CN=HCM synthetic test CA","-addext","basicConstraints=critical,CA:TRUE")
        openssl("req","-newkey","rsa:2048","-nodes","-keyout",root/"leaf.key","-out",root/"leaf.csr","-subj","/CN="+NAMES[0])
        ext=root/"ext"
        ext.write_text("basicConstraints=critical,CA:FALSE\nsubjectAltName=DNS:"+NAMES[0]+",DNS:"+NAMES[1]+"\nextendedKeyUsage=serverAuth\n")
        openssl("x509","-req","-in",root/"leaf.csr","-CA",root/"ca.pem","-CAkey",root/"ca.key","-CAcreateserial",
                "-out",root/"leaf.pem","-days","2","-extfile",ext)
        openssl("genpkey","-algorithm","RSA","-out",root/"wrong.key","-pkeyopt","rsa_keygen_bits:2048")
        chain=root/"chain.pem"
        chain.write_bytes((root/"leaf.pem").read_bytes()+(root/"ca.pem").read_bytes())
        # Only this process trusts the synthetic fixture CA; never change the system trust store.
        with patch.object(m,"atomic",side_effect=self.write),patch.object(m.os,"chown"),patch.object(m.grp,"getgrnam",return_value=Mock(gr_gid=os.getgid())),patch.dict(os.environ,{"SSL_CERT_FILE":str(root/"ca.pem")}):
            pair=m.stage_pair(NAMES,chain,root/"leaf.key")
            self.assertTrue(pair.is_dir())
            with self.assertRaises(m.Error):m.stage_pair(NAMES,chain,root/"wrong.key")
            with self.assertRaises(m.Error):m.stage_pair((NAMES[0],"wrong.example.test"),chain,root/"leaf.key")
            self.assertEqual(set(root.glob("pair-*")),{self.pair,pair})

if __name__=="__main__":unittest.main()

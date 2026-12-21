import ast
import importlib.util
import json
import pathlib
import tempfile
import unittest
from unittest.mock import patch, Mock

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
        with patch.object(m,"atomic",side_effect=self.write),patch.object(m,"run",return_value=Mock(returncode=0)),patch.object(m,"local_https",side_effect=m.Error("fixture")):
            with self.assertRaises(m.Error):m.activate(NAMES,"dns",self.pair)
        self.assertEqual(m.current(NAMES),("auto",None))
        self.assertFalse((self.ssl/"mode.json").exists())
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
    def test_dns_token_not_in_argv(self):
        with patch.object(m,"prepare_certbot"),patch.object(m,"atomic",side_effect=self.write),patch.object(m.getpass,"getpass",return_value="x"*40),patch("builtins.input",return_value="ops@example.test"),patch.object(m,"run") as run:
            m.dns_issue(NAMES)
        self.assertNotIn("x"*40,str(run.call_args))
        self.assertIn("x"*40,(self.ssl/"cloudflare.ini").read_text())

if __name__=="__main__":unittest.main()

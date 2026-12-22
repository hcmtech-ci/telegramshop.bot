import importlib.util
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch, MagicMock

ROOT=Path(__file__).resolve().parents[2]
def load(name,file):
    spec=importlib.util.spec_from_file_location(name,ROOT/file)
    module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
    return module
setup=load("guided_setup","deploy/public-distribution/setup.py")
cli=load("hcm_cli","deploy/public-distribution/hcm-manager.py")

class GuidedTests(unittest.TestCase):
    def test_validation_and_secrets(self):
        self.assertTrue(setup.DOMAIN.fullmatch("admin.example.com"))
        for v in ("https://a.example","a.example/path","a;evil.example","-bad.example"):
            self.assertFalse(setup.DOMAIN.fullmatch(v))
        self.assertTrue(setup.TOKEN.fullmatch("123456:abcdefghijklmnopqrstuv"))
        with self.assertRaises(setup.SetupError): setup.env_bytes({"TOKEN":"bad\nINJECT=1"})
        self.assertNotEqual(setup.caddyfile("a.example","b.example"),"")
        self.assertIn("respond 404",setup.caddyfile("a.example","b.example"))
        with patch.object(setup,"secure_prompt",side_effect=["bad","123456:abcdefghijklmnopqrstuv"]):
            self.assertEqual(setup.ask("token",lambda s:bool(setup.TOKEN.fullmatch(s)),secret=True),
                             "123456:abcdefghijklmnopqrstuv")

    def test_telegram_preflight(self):
        import io
        token = "123456:" + "x" * 24
        def response(result):
            return io.BytesIO(json.dumps({"ok": True, "result": result}).encode())
        for polling, webhook in ((False, ""), (True, ""), (True, "https://example.invalid/webhook")):
            opener = MagicMock()
            opener.open.side_effect = [response({"id": 123456, "is_bot": True}), response({"url": webhook})]
            with patch.object(setup.urllib.request, "build_opener", return_value=opener):
                if webhook:
                    with self.assertRaisesRegex(setup.SetupError, "webhook is configured"):
                        setup.telegram_preflight(token, polling)
                else:
                    setup.telegram_preflight(token, polling)
            self.assertEqual(opener.open.call_count, 2 if polling else 1)

    def test_telegram_preflight_invalid_and_network_errors_do_not_leak_token(self):
        token = "123456:" + "x" * 24
        for failure in (setup.urllib.error.HTTPError("https://api.telegram.org/bot" + token,401,"bad",{},None),
                        OSError("secret URL contains " + token)):
            opener = MagicMock()
            opener.open.side_effect = failure
            with patch.object(setup.urllib.request, "build_opener", return_value=opener):
                with self.assertRaises(setup.SetupError) as caught:
                    setup.telegram_preflight(token, True)
            self.assertNotIn(token, str(caught.exception))

    def exercise(self,fail=False,managed=False):
        with tempfile.TemporaryDirectory(dir=ROOT) as td:
            root=Path(td); base=root/"pkg";base.mkdir()
            (base/"manifest.sig").write_bytes(b"fixture")
            names=["release-public.pem","setup.py","manage.py","hcm-manager.py","hcm-cli.sh",
                   "hcm-update-worker.py","hcm-update.service","hcm-update.path"]
            for n in names:(base/n).write_text(n)
            (base/"manifest.json").write_text(json.dumps({"version":"v1.0.0_hcm","files":{n:"0"*64 for n in names}}))
            paths={"BASE":base,"CONFIG":root/"etc/config","DATA":root/"var/data","QUEUE":root/"var/queue",
                "STATUS":root/"var/status","BACKUPS":root/"var/backups","UNIT":root/"units",
                "LIB":root/"lib","RELEASE":root/"release","CLI":root/"bin/hcm", "HTTPS_DATA":root/"var/https"}
            (root/"etc").mkdir()
            calls=[]
            def command(*args,**kw):
                args=list(map(str,args));calls.append((args,kw))
                if any(x.endswith("manage.py") for x in args): paths["RELEASE"].mkdir(parents=True)
                if args[0]=="systemctl" and args[1]=="start" and fail:
                    raise setup.SetupError("fixture failure")
                return b""
            def directory(path,user,mode):
                path.mkdir(parents=True);path.chmod(mode)
            original_env_bytes=setup.env_bytes
            def portable_env(values):
                return original_env_bytes({k:v.replace(chr(92),"/") for k,v in values.items()})
            with patch.object(setup,"env_bytes",side_effect=portable_env),patch.multiple(setup,**paths),patch.object(setup,"fresh_paths"),\
                 patch.object(setup,"command",side_effect=command),patch.object(setup,"owner_dir",side_effect=directory),\
                 patch.object(setup,"telegram_preflight"),patch.object(setup,"health") as health:
                if fail:
                    with self.assertRaises(setup.SetupError):
                        setup.install(setup.PIN,"a.example","b.example","org/repo","owner","123","a"*20,"123456:"+"x"*24,False,managed)
                    self.assertTrue(any(a[:2]==["systemctl","stop"] for a,_ in calls))
                    self.assertTrue((paths["CONFIG"]/"service.env").exists())
                else:
                    setup.install(setup.PIN,"a.example","b.example","org/repo","owner","123","a"*20,"123456:"+"x"*24,False,managed)
                    cfg=(paths["CONFIG"]/"service.env").read_text()
                    self.assertIn("GO_ENABLE_TELEGRAM_BOT=0",cfg)
                    self.assertIn("FERNET_KEY=",cfg)
                    self.assertTrue(paths["CLI"].exists())
                    health.assert_called_once_with("http://127.0.0.1:8099/health", 30)
                    self.assertFalse(any("hcm-https.service" in a for a,_ in calls))
                    if managed:
                        self.assertEqual((paths["CONFIG"] / "Caddyfile").read_text(), setup.PENDING_CADDYFILE)
                        self.assertTrue((paths["UNIT"] / "hcm-https.service").is_file())
                    bootstrap=next(kw for a,kw in calls if "init-databases" in a)
                    self.assertNotIn("a"*20," ".join(next(a for a,_ in calls if "init-databases" in a)))
                    self.assertEqual(bootstrap["data"],b"a"*20+b"\n"+b"a"*20+b"\n")
                    self.assertTrue(any("release-backup" in a for a,_ in calls))
            os.umask(0o022)
    def test_install(self): self.exercise()
    def test_failure_preserves_state(self): self.exercise(True)
    def test_managed_install_leaves_tls_pending(self): self.exercise(managed=True)
    def test_exclusive_write(self):
        with tempfile.TemporaryDirectory(dir=ROOT) as td:
            p=Path(td)/"file";setup.write_new(p,b"first")
            with self.assertRaises(FileExistsError):setup.write_new(p,b"second")
            self.assertEqual(p.read_bytes(),b"first")

class CLITests(unittest.TestCase):
    def test_every_direct_command(self):
        with patch.object(cli,"root"),patch.object(cli,"service") as service,patch.object(cli,"status") as status,\
             patch.object(cli,"logs") as logs,patch.object(cli,"check_update") as check,\
             patch.object(cli,"protected") as protected,patch.object(cli,"domain") as domain,\
             patch.object(cli,"backup") as backup,patch.object(cli,"restore") as restore,\
             patch.object(cli,"info") as info,patch.object(cli,"repair") as repair,patch.object(cli,"uninstall") as uninstall, patch.object(cli,"ssl") as ssl:
            for cmd in cli.COMMANDS: cli.dispatch(cmd)
            self.assertEqual(service.call_count,3)
            self.assertEqual(protected.call_count,5)
            for fn in (status,logs,check,domain,backup,restore,info,repair,uninstall,ssl):fn.assert_called_once()
        with self.assertRaises(cli.Error):cli.dispatch("unknown")
    def test_menu_mapping(self):
        self.assertEqual(len(cli.ACTIONS),len(cli.COMMANDS))
        for i,cmd in enumerate(cli.COMMANDS,1):
            with patch.object(cli,"status"),patch.object(cli,"dispatch") as dispatch,\
                 patch.object(cli.sys.stdin,"isatty",return_value=True),patch.object(cli.sys,"argv",["hcm"]),\
                 patch.object(cli.os,"geteuid",return_value=0,create=True),patch("builtins.input",side_effect=[str(i),"","0"]):
                cli.main();dispatch.assert_called_once_with(cmd)
    def test_protected_requires_owner(self):
        api=MagicMock();api.login.side_effect=cli.Error("denied")
        with patch.object(cli,"OwnerAPI",return_value=api):
            with self.assertRaises(cli.Error):cli.protected("update")
        api.close.assert_called_once()
        api.post.assert_not_called()
    def test_signed_update_requires_verified_available(self):
        api=MagicMock()
        api.request.return_value={"ready":True}
        api.post.return_value={"state":"unavailable"}
        with patch.object(cli,"OwnerAPI",return_value=api):
            with self.assertRaises(cli.Error):cli.protected("update")
        api.post.assert_called_once_with("/api/console/releases/check",{})
    def test_log_redaction(self):
        import io,contextlib
        raw=json.dumps({"MESSAGE":"error token=private-test-value","__REALTIME_TIMESTAMP":"1000000"}).encode()
        with patch.object(cli,"run",return_value=raw),contextlib.redirect_stdout(io.StringIO()) as out:
            cli.logs()
        self.assertNotIn("private-test-value",out.getvalue())
    def test_rollback_requires_previous(self):
        api=MagicMock();api.request.return_value={"ready":True,"progress":{"state":"idle"}}
        with patch.object(cli,"OwnerAPI",return_value=api):
            with self.assertRaises(cli.Error):cli.protected("rollback")
        api.post.assert_not_called()

class WorkflowTests(unittest.TestCase):
    def test_service_confirmation(self):
        with patch.object(cli,"confirm",side_effect=cli.Error("cancelled")),patch.object(cli,"run") as run:
            with self.assertRaises(cli.Error): cli.service("stop")
            run.assert_not_called()
        with patch.object(cli,"run") as run,patch.object(cli,"state",return_value="active"):
            cli.service("start")
            run.assert_called_once_with("systemctl","start","hcm-go.service")
    def test_signed_update_and_rollback_requests(self):
        for action,worker,release,target in (
            ("update",{"ready":True},{"state":"available","latest":"v1.1.0_hcm"},"v1.1.0_hcm"),
            ("rollback",{"ready":True,"progress":{"state":"completed","previous":"v1.0.0_hcm"}},None,"v1.0.0_hcm")):
            api=MagicMock()
            api.request.return_value=worker
            if release: api.post.side_effect=[release,{}]
            with patch.object(cli,"OwnerAPI",return_value=api),patch.object(cli,"confirm"):
                cli.protected(action)
            api.post.assert_called_with("/api/console/releases/job",{"action":action,"version":target})
            api.close.assert_called_once()
    def test_admin_and_emergency(self):
        api=MagicMock()
        with patch.object(cli,"OwnerAPI",return_value=api),patch.object(cli,"secret",return_value="fixture-password-123456"):
            cli.protected("admin")
        api.post.assert_called_once_with("/api/console/password",{"password":"fixture-password-123456","confirm":"fixture-password-123456"})
        api=MagicMock();api.request.return_value={"GlobalStop":False,"StopRevision":4}
        with patch.object(cli,"OwnerAPI",return_value=api),patch("builtins.input",return_value="fixture"),patch.object(cli,"confirm"):
            cli.protected("emergency-stop")
        api.post.assert_called_once_with("/api/health/global/stop",{"revision":4,"confirm":"STOP global","reason":"fixture"})
    def test_telegram_uses_existing_revision(self):
        api=MagicMock();api.request.return_value={"reminder_minutes":15,"low_quota_percent":10,"revision":2}
        with patch.object(cli,"OwnerAPI",return_value=api),patch.object(cli,"secret",return_value=""),patch.object(cli,"confirm"),patch.object(cli,"config",return_value={}),patch.object(cli,"save_config"),patch("builtins.input",side_effect=["keep","no"]):
            cli.protected("telegram")
        api.post.assert_called_once_with("/api/console/bot-settings",{"token":"","reminder_minutes":15,"low_quota_percent":10,"revision":2})
    def test_backup_restarts_after_failure(self):
        calls=[]
        def run(*args,**kw):
            calls.append((args,kw))
            if "release-backup" in args: raise cli.Error("fixture failure")
            return b""
        with patch.object(cli,"config",return_value={"BACKUP_ENCRYPTION_KEY":"fixture-only"}),patch.object(cli,"version",return_value="v1.0.0_hcm"),patch.object(cli,"confirm"),patch.object(cli,"state",return_value="active"),patch.object(cli,"run",side_effect=run):
            with self.assertRaises(cli.Error): cli.backup()
        self.assertEqual(calls[-1][0],("systemctl","start","hcm-go.service"))
        self.assertNotIn("fixture-only",str(calls[-2][0]))
    def test_restore_failure_leaves_service_stopped(self):
        with tempfile.TemporaryDirectory(dir=ROOT) as td:
            archive=Path(td)/"backup.enc";archive.write_bytes(b"fixture")
            calls=[]
            def run(*args,**kw):
                calls.append(args)
                if "restore-start" in args: raise cli.Error("fixture failure")
                return b""
            with patch.object(cli,"config",return_value={"BACKUP_ENCRYPTION_KEY":"fixture-only"}),patch.object(cli,"version",return_value="v1.0.0_hcm"),patch.object(cli,"confirm"),patch("builtins.input",return_value=str(archive)),patch.object(cli,"run",side_effect=run):
                with self.assertRaises(cli.Error): cli.restore()
            self.assertFalse(any("start" in a for a in calls))
    def test_domain_preserves_imported_certificate(self):
        with tempfile.TemporaryDirectory(dir=ROOT) as folder:
            config = Path(folder)
            env = config / "service.env"
            caddy = config / "Caddyfile"
            env.write_text("fixture")
            caddy.write_text("fixture custom TLS paths")
            origins = {"ADMIN_WEB_ORIGIN": "https://admin.example.test",
                       "MINI_APP_ORIGIN": "https://mini.example.test"}
            source = ROOT / "deploy/public-distribution/setup.py"
            import hashlib
            manifest = {"files": {"setup.py": hashlib.sha256(source.read_bytes()).hexdigest()}}
            with patch.multiple(cli, CONFIG=config, ENV=env, ARCHIVE=source.parent), \
                 patch.object(cli, "config", return_value=origins), \
                 patch.object(cli, "managed_https", return_value=True), \
                 patch.object(cli, "verified_manifest", return_value=manifest), \
                 patch.object(cli, "run") as run, patch("builtins.input") as user_input:
                with self.assertRaisesRegex(cli.Error, "imported"):
                    cli.domain()
                run.assert_not_called()
                user_input.assert_not_called()
            self.assertEqual(caddy.read_text(), "fixture custom TLS paths")

    def test_domain_refuses_concurrent_ssl_operation(self):
        with tempfile.TemporaryDirectory(dir=ROOT) as folder:
            config = Path(folder)
            env, caddy = config / "service.env", config / "Caddyfile"
            env.write_bytes(b"fixture")
            caddy.write_bytes(setup.caddyfile("admin.example.test", "mini.example.test").encode())
            origins = {"ADMIN_WEB_ORIGIN": "https://admin.example.test",
                       "MINI_APP_ORIGIN": "https://mini.example.test"}
            source = ROOT / "deploy/public-distribution/setup.py"
            import hashlib
            manifest = {"files": {"setup.py": hashlib.sha256(source.read_bytes()).hexdigest()}}
            helper = MagicMock()
            helper.Error = type("LockError", (Exception,), {})
            helper.locked_configuration.side_effect = helper.Error("SSL operation busy")
            with patch.multiple(cli, CONFIG=config, ENV=env, ARCHIVE=source.parent), \
                 patch.object(cli, "config", return_value=origins), \
                 patch.object(cli, "managed_https", return_value=True), \
                 patch.object(cli, "verified_manifest", return_value=manifest), \
                 patch.object(cli, "load_ssl_helper", return_value=helper), \
                 patch.object(cli, "apply_domain") as apply, patch.object(cli, "confirm"), \
                 patch("builtins.input", side_effect=["new-admin.example.test", "new-mini.example.test"]):
                with self.assertRaisesRegex(cli.Error, "SSL operation busy"):
                    cli.domain()
                apply.assert_not_called()

    def test_external_domain_never_changes_services(self):
        with patch.object(cli,"config",return_value={}),patch.object(cli,"managed_https",return_value=False),patch.object(cli,"run") as run:
            with self.assertRaises(cli.Error): cli.domain()
            run.assert_not_called()

class SSLMenuTests(unittest.TestCase):
    def test_certificate_selection_reuses_existing_dns_lineage(self):
        ssl = load("hcm_ssl_selection", "deploy/hcm-ssl.py")
        names = ("admin.example.test", "mini.example.test")
        with tempfile.TemporaryDirectory(dir=ROOT) as folder:
            cert, key = Path(folder) / "cert.pem", Path(folder) / "key.pem"
            cert.touch()
            key.touch()
            with patch.object(ssl, "lineage", return_value=(cert, key)), \
                 patch.object(ssl, "require_backend"), patch.object(ssl, "prompt", return_value=True), \
                 patch.object(ssl, "stage_pair", return_value=Path(folder)) as stage, \
                 patch.object(ssl, "activate") as activate, patch.object(ssl, "acme_command") as issue, \
                 patch("builtins.input", return_value="1"):
                ssl.select_certificate(names)
            stage.assert_called_once_with(names, cert, key)
            activate.assert_called_once_with(names, "dns", Path(folder), after_verify=ssl.install_timer)
            issue.assert_not_called()

    def test_certificate_selection_imports_manual_paths_after_confirmation(self):
        ssl = load("hcm_ssl_selection", "deploy/hcm-ssl.py")
        names = ("admin.example.test", "mini.example.test")
        with patch.object(ssl, "lineage", return_value=(Path("missing-cert"), Path("missing-key"))), \
             patch.object(ssl, "require_backend"), patch.object(ssl, "prompt", return_value=True), \
             patch.object(ssl, "stage_pair", return_value=Path("staging")) as stage, \
             patch.object(ssl, "activate") as activate, \
             patch("builtins.input", side_effect=["2", "/fixture/cert.pem", "/fixture/key.pem"]):
            ssl.select_certificate(names)
        stage.assert_called_once_with(names, "/fixture/cert.pem", "/fixture/key.pem")
        activate.assert_called_once_with(names, "manual", Path("staging"), after_verify=ssl.disable_timer)

    def test_certificate_selection_refuses_missing_managed_files(self):
        ssl = load("hcm_ssl_selection", "deploy/hcm-ssl.py")
        names = ("admin.example.test", "mini.example.test")
        with tempfile.TemporaryDirectory(dir=ROOT) as folder:
            root = Path(folder)
            with patch.object(ssl, "lineage", return_value=(root / "missing-cert", root / "missing-key")), \
                 patch.object(ssl, "stage_pair") as stage, patch("builtins.input", return_value="1"):
                with self.assertRaisesRegex(ssl.Error, "Issue one first"):
                    ssl.select_certificate(names)
                stage.assert_not_called()

    def test_interactive_menu_releases_lock_and_returns_after_error(self):
        from contextlib import contextmanager

        ssl = load("hcm_ssl_menu", "deploy/hcm-ssl.py")
        names = ("admin.example.test", "mini.example.test")
        events = []

        @contextmanager
        def locked():
            events.append("locked")
            try:
                yield names
            finally:
                events.append("released")

        def act(choice, observed_names):
            self.assertEqual(observed_names, names)
            events.append(choice)
            if choice == "4":
                raise ssl.Error("renewal test failure")

        with patch.object(ssl, "locked_configuration", locked), patch.object(ssl, "run_choice", act), \
             patch("builtins.input", side_effect=["invalid", "4", "5", "0"]), patch("sys.stderr") as stderr:
            ssl.interactive_menu()
        self.assertEqual(events, ["locked", "4", "released", "locked", "5", "released"])
        self.assertIn("renewal test failure", "".join(call.args[0] for call in stderr.write.call_args_list))


if __name__=="__main__":unittest.main()


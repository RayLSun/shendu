#!/usr/bin/env python3
import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

MATRIX = []


def record(name, detail=""):
    MATRIX.append({"name": name, "status": "passed", "detail": detail})
    print(f"PASS {name}{': ' + detail if detail else ''}")


def free_port():
    sock = socket.socket()
    sock.bind(("127.0.0.1", 0))
    port = sock.getsockname()[1]
    sock.close()
    return port


def clean_env(root, extra=None):
    env = os.environ.copy()
    for key in list(env):
        if key.startswith(("HERMES_", "CODEX_", "DSH_", "DEEPSEEK_", "WORKBUDDY_", "SHENDU_")):
            env.pop(key, None)
    env.update({
        "HOME": str(root / "home"),
        "XDG_CONFIG_HOME": str(root / "xdg"),
        "SHENDU_CONFIG_DIR": str(root / "config"),
        "SHENDU_DB": str(root / "config" / "shendu.db"),
        "TMPDIR": str(root / "tmp"),
        "PATH": str(root / "bin") + os.pathsep + "/usr/bin" + os.pathsep + "/bin",
    })
    for directory in ("home", "xdg", "config", "tmp", "bin"):
        (root / directory).mkdir(parents=True, exist_ok=True)
    if os.name == "nt":
        # os.UserHomeDir reads USERPROFILE on Windows; keep instruction files
        # and configs away from the developer's real profile.
        env["USERPROFILE"] = str(root / "home")
    if extra:
        env.update(extra)
    return env


def run(binary, args, env, timeout=30, check=True):
    proc = subprocess.run([binary, *args], env=env, text=True, encoding="utf-8", stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout)
    if check and proc.returncode != 0:
        raise AssertionError(f"command failed: {args}\nstdout={proc.stdout}\nstderr={proc.stderr}")
    return proc


def run_json(binary, args, env):
    proc = run(binary, args, env)
    return json.loads(proc.stdout)


def git_bash():
    for root in (os.environ.get("ProgramW6432"), os.environ.get("ProgramFiles"), os.path.join(os.environ.get("LOCALAPPDATA", ""), "Programs")):
        candidate = Path(root) / "Git" / "bin" / "bash.exe"
        if root and candidate.is_file():
            return candidate
    raise SystemExit("Windows matrix needs Git for Windows (bash.exe) to run sh fixtures")


def write_exec(path, body):
    # Windows cannot execute extensionless sh scripts; keep the script and add a
    # .cmd shim so exec.LookPath (PATHEXT) finds it and bash runs the real body.
    script = path.with_name(path.name + ".sh") if os.name == "nt" else path
    script.write_text("#!/bin/sh\n" + body, encoding="utf-8")
    script.chmod(0o755)
    if os.name == "nt":
        shim = path.with_name(path.name + ".cmd")
        shim.write_text(f'@echo off\n"{git_bash()}" "{script}" %*\nexit /b %ERRORLEVEL%\n', encoding="utf-8")


def class_server(handler_cls):
    server = ThreadingHTTPServer(("127.0.0.1", 0), handler_cls)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    return server


def wait_http(url):
    import urllib.request
    for _ in range(100):
        try:
            urllib.request.urlopen(url, timeout=.2).read()
            return
        except Exception:
            time.sleep(.05)
    raise AssertionError(f"service did not become ready: {url}")


def main():
    if len(sys.argv) != 2:
        raise SystemExit("usage: onboarding-matrix.py /absolute/path/to/shendu")
    binary = str(Path(sys.argv[1]).resolve())
    if not os.access(binary, os.X_OK):
        raise SystemExit(f"not executable: {binary}")
    root = Path(tempfile.mkdtemp(prefix="shendu-onboarding-matrix-"))
    service_url = None
    try:
        project = root / "project"
        project.mkdir()
        (project / ".shendu").mkdir()
        (project / ".shendu" / "project.json").write_text('{"project_key":"test:matrix","title":"接入矩阵"}', encoding="utf-8")

        env = clean_env(root)
        report = run_json(binary, ["init", "--auto", "--dry-run", "--json", "--url", "http://127.0.0.1:1", "--no-start", "--cwd", str(project)], env)
        assert report["dry_run"] is True and report["verification"]["credential_issued"] is False
        record("clean HOME dry-run", report["status"])

        class WrongHandler(BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(b'{"ok":true,"service":"other"}')
            def log_message(self, *_):
                pass

        wrong = class_server(WrongHandler)
        try:
            proc = run(binary, ["init", "--auto", "--json", "--url", f"http://127.0.0.1:{wrong.server_port}", "--no-start", "--cwd", str(project)], env, check=False)
            assert proc.returncode != 0 and "service_identity_mismatch" in proc.stderr
        finally:
            wrong.shutdown()
        record("wrong service HTTP 200 rejected")

        class LegacyHandler(BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(b'{"ok":true,"service":"shendu","version":"0.0.1","local_only":true}')
            def log_message(self, *_):
                pass

        legacy = class_server(LegacyHandler)
        try:
            proc = run(binary, ["init", "--auto", "--json", "--url", f"http://127.0.0.1:{legacy.server_port}", "--no-start", "--cwd", str(project)], env, check=False)
            assert proc.returncode != 0 and "legacy_incompatible" in proc.stderr
        finally:
            legacy.shutdown()
        record("legacy health rejected")

        occupied = socket.socket()
        occupied.bind(("127.0.0.1", 0))
        occupied.listen()
        try:
            port = occupied.getsockname()[1]
            proc = run(binary, ["init", "--auto", "--json", "--url", f"http://127.0.0.1:{port}", "--cwd", str(project)], env, check=False)
            assert proc.returncode != 0 and "port_conflict" in proc.stderr
        finally:
            occupied.close()
        record("unknown port owner refused without kill")

        generic = root / "bin" / "mystery-agent"
        write_exec(generic, 'if [ "$1" = "--version" ]; then echo "mystery 1.0"; exit 0; fi\nif [ "$1" = "mcp" ] && [ "$2" = "--help" ]; then echo "MCP add remove list get"; exit 0; fi\nexit 2\n')
        report = run_json(binary, ["init", "--auto", "--dry-run", "--json", "--agent", "mystery-agent", "--kind", "generic", "--url", "http://127.0.0.1:1", "--no-start", "--cwd", str(project)], env)
        assert report["detection"]["level"] == "C" and report["detection"]["adapter"] == "agent-mcp-manual"
        assert any("MCP initialize" in action for action in report["next_actions"])
        record("generic executable can reach C", report["detection"]["identity_status"])

        codex_env = clean_env(root / "codex-old")
        codex_env["CODEX_HOME"] = str(root / "codex-old" / "codex-home")
        Path(codex_env["CODEX_HOME"]).mkdir(parents=True, exist_ok=True)
        codex = root / "codex-old" / "bin" / "codex"
        write_exec(codex, 'if [ "$1" = "--version" ]; then echo "codex-cli 0.139.0"; exit 0; fi\nif [ "$1" = "mcp" ] && [ "$2" = "--help" ]; then echo "MCP add remove list get"; exit 0; fi\nif [ "$1" = "mcp" ] && [ "$2" = "get" ]; then echo "no mcp server" >&2; exit 1; fi\nif [ "$1" = "features" ] && [ "$2" = "list" ]; then echo "hooks stable true"; exit 0; fi\nexit 2\n')
        report = run_json(binary, ["init", "--auto", "--dry-run", "--json", "--agent", "codex", "--kind", "codex", "--url", "http://127.0.0.1:1", "--no-start", "--cwd", str(project)], codex_env)
        app = Path("/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex")
        if app.exists():
            assert report["detection"]["ambiguities"], report["detection"]
            assert report["detection"]["auto_install"] is False
            record("Codex PATH + App ambiguity does not install hooks")
        else:
            record("Codex App ambiguity", "skipped: ChatGPT.app absent")

        explicit_env = clean_env(root / "codex-explicit")
        explicit_env["CODEX_HOME"] = str(root / "codex-explicit" / "codex-home")
        Path(explicit_env["CODEX_HOME"]).mkdir(parents=True, exist_ok=True)
        explicit_codex = root / "codex-explicit" / "bin" / "codex"
        write_exec(explicit_codex, 'if [ "$1" = "--version" ]; then echo "codex-cli 0.172.0"; exit 0; fi\nif [ "$1" = "mcp" ] && [ "$2" = "--help" ]; then echo "MCP add remove list get"; exit 0; fi\nif [ "$1" = "features" ] && [ "$2" = "list" ]; then echo "hooks stable true"; exit 0; fi\nif [ "$1" = "app-server" ]; then echo "unexpected app-server" >&2; exit 99; fi\nexit 2\n')
        report = run_json(binary, ["init", "--auto", "--dry-run", "--json", "--agent", "codex", "--kind", "codex", "--executable", str(explicit_codex), "--url", "http://127.0.0.1:1", "--no-start", "--cwd", str(project)], explicit_env)
        assert report["detection"]["runtime_source"] == "explicit" and report["detection"]["level"] == "A"
        trust = next(item for item in report["detection"]["evidence"] if item["capability"] == "hooks_trust")
        assert trust["attempted"] is False
        record("explicit Codex runtime A with deferred dry-run trust")

        # Isolate from a host that really has the bridge installed; without it
        # DSH would be A level here and the wrapper path would never be exercised.
        dsh_env = clean_env(root / "dsh", {"DSH_HOME": str(root / "dsh" / "no-bridge")})
        dsh_root = root / "dsh" / "install"
        dsh_bin = dsh_root / "runtime" / "cli" / "bin" / "dsh"
        dsh_bin.parent.mkdir(parents=True)
        write_exec(dsh_bin, 'if [ "$1" = "--version" ]; then echo "0.2.2-rc.5"; exit 0; fi\nif [ "$1" = "mcp" ]; then echo "unknown command"; exit 2; fi\nexit 2\n')
        dsh_env["DSH_INSTALL_DIR"] = str(dsh_root)
        report = run_json(binary, ["init", "--auto", "--dry-run", "--json", "--agent", "deepseek-harness", "--kind", "deepseek", "--url", "http://127.0.0.1:1", "--no-start", "--cwd", str(project)], dsh_env)
        assert report["detection"]["level"] == "B"
        mcp = next(item for item in report["detection"]["evidence"] if item["capability"] == "native_mcp")
        assert mcp["reason"] == "execution_failed" and mcp["attempted"] is True
        record("DSH install-dir launcher reports unverified MCP, not unsupported")

        bridge_home = root / "dsh-bridge"
        bridge_pkg = bridge_home / "profiles" / "node_modules" / "@deepseek-ai" / "dsh-hooks-codex"
        bridge_pkg.mkdir(parents=True)
        (bridge_pkg / "package.json").write_text('{"name":"@deepseek-ai/dsh-hooks-codex"}', encoding="utf-8")
        bridge_env = clean_env(root / "dsh-bridge-env", {"DSH_HOME": str(bridge_home), "SHENDU_DSH_PROFILE": "desktop"})
        report = run_json(binary, ["init", "--auto", "--dry-run", "--json", "--agent", "deepseek-harness", "--kind", "deepseek", "--url", "http://127.0.0.1:1", "--no-start", "--cwd", str(project)], bridge_env)
        detection = report["detection"]
        assert detection["level"] == "A" and detection["adapter"] == "dsh-hooks", detection
        assert "session.ended" not in detection["auto_covered_events"]
        assert detection["config_paths"] and detection["config_paths"][0].endswith("cordis.patch.yml")
        assert not (bridge_home / "profiles" / "desktop" / "cordis.patch.yml").exists()
        record("DSH hooks bridge: dry-run reports A level and writes nothing")

        hermes_root = root / "hermes"
        hermes_env = clean_env(hermes_root)
        hermes_env["HERMES_CONFIG"] = str(hermes_root / "hermes" / "config.yaml")
        hermes_env["HERMES_SESSION_ID"] = "matrix-session"
        hermes = hermes_root / "bin" / "hermes"
        write_exec(hermes, 'if [ "$1" = "--version" ]; then echo "hermes 1.0"; exit 0; fi\nif [ "$1" = "hooks" ] && [ "$2" = "--help" ]; then echo "Hermes hooks doctor install"; exit 0; fi\nexit 2\n')
        port = free_port()
        service_url = f"http://127.0.0.1:{port}"
        first = run_json(binary, ["init", "--auto", "--json", "--agent", "hermes-matrix", "--kind", "hermes", "--url", service_url, "--cwd", str(project)], hermes_env)
        assert first["status"] == "restart_required", first
        second = run_json(binary, ["init", "--auto", "--json", "--agent", "hermes-matrix", "--kind", "hermes", "--url", service_url, "--cwd", str(project)], hermes_env)
        assert second["status"] == "verification_required", second
        payload = json.dumps({"hook_event_name": "on_session_start", "session_id": "matrix-session", "cwd": str(project)})
        hook = subprocess.run([binary, "hook", "hermes", "--agent", "hermes-matrix", "--event", "on_session_start", "--url", service_url], env=hermes_env, input=payload, text=True, encoding="utf-8", stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        assert hook.returncode == 0, hook.stderr
        third = run_json(binary, ["init", "--auto", "--json", "--agent", "hermes-matrix", "--kind", "hermes", "--url", service_url, "--cwd", str(project)], hermes_env)
        assert third["status"] == "ready", third
        assert third["verification"]["runtime_observed"] is True
        record("Hermes repeat-init verification then fresh real hook event unlocks ready")

        soul = Path(hermes_env["HOME"]) / ".hermes" / "SOUL.md"
        assert soul.is_file() and "shendu:task-tracking" in soul.read_text(encoding="utf-8"), "standing instructions not installed for Hermes"
        record("Hermes init installs standing instructions into SOUL.md")

        hermes_cfg = Path(hermes_env["HERMES_CONFIG"]).read_text(encoding="utf-8")
        assert "mcp_servers:" in hermes_cfg and "shendu:" in hermes_cfg and "transport: stdio" in hermes_cfg, "Hermes MCP server not registered"
        record("Hermes init registers the Shendu MCP server in config.yaml")

        dsh_patch = bridge_home / "profiles" / "desktop" / "cordis.patch.yml"
        dsh_patch.parent.mkdir(parents=True, exist_ok=True)
        dsh_patch.write_text("- id: llm-pi-ai\n  name: \"@deepseek-ai/dsh-llm-pi-ai\"\n  config:\n    providers: {}\n", encoding="utf-8")
        bridge_env["SHENDU_URL"] = service_url
        installed = run_json(binary, ["init", "--auto", "--json", "--agent", "deepseek-harness", "--kind", "deepseek", "--cwd", str(project)], bridge_env)
        assert installed["status"] == "restart_required" and installed["install"]["changed"] is True, installed
        patch_text = dsh_patch.read_text(encoding="utf-8")
        assert "llm-pi-ai" in patch_text and "shendu-hooks-codex" in patch_text and "@deepseek-ai/dsh-hooks-codex" in patch_text, patch_text
        hooks_file = Path(bridge_env["SHENDU_CONFIG_DIR"]) / "dsh" / "hooks.json"
        hooks_text = hooks_file.read_text(encoding="utf-8")
        assert '"SessionEnd"' not in hooks_text and '"timeout": 30' in hooks_text, hooks_text
        again = run_json(binary, ["init", "--auto", "--json", "--agent", "deepseek-harness", "--kind", "deepseek", "--cwd", str(project)], bridge_env)
        assert again["install"]["changed"] is False, again
        assert list(dsh_patch.parent.glob("cordis.patch.yml.shendu-backup-*")), "patch backup missing"
        agents_md = bridge_home / "AGENTS.md"
        assert agents_md.is_file() and "shendu:task-tracking" in agents_md.read_text(encoding="utf-8"), "standing instructions not installed for DSH"
        record("DSH init installs standing instructions into ~/.dsh/AGENTS.md")

        claude_home = root / "claude-home"
        claude_home.mkdir()
        (claude_home / "settings.json").write_text('{"permissions":{"allow":"Bash(ls)"}}', encoding="utf-8")
        claude_env = clean_env(root / "claude-env", {"CLAUDE_CONFIG_DIR": str(claude_home), "SHENDU_URL": service_url})
        write_exec(Path(claude_env["PATH"].split(os.pathsep)[0]) / "claude", 'if [ "$1" = "mcp" ] && [ "$2" = "--help" ]; then echo "Usage: mcp add remove list get"; exit 0; fi\nif [ "$1" = "mcp" ]; then exit 0; fi\nexit 2\n')
        installed = run_json(binary, ["init", "--auto", "--json", "--agent", "claude", "--kind", "claude", "--cwd", str(project)], claude_env)
        assert installed["status"] == "restart_required" and installed["detection"]["adapter"] == "claude-hooks", installed
        settings = json.loads((claude_home / "settings.json").read_text(encoding="utf-8"))
        assert settings["permissions"]["allow"] == "Bash(ls)" and "SessionStart" in settings["hooks"], settings
        assert "mcp" in installed["detection"]["capabilities"] and "mcp add shendu" in installed["install"]["description"], installed["install"]["description"]
        claude_md = claude_home / "CLAUDE.md"
        assert claude_md.is_file() and "shendu:task-tracking" in claude_md.read_text(encoding="utf-8")
        record("Claude Code init merges hooks into settings.json, keeps user keys, installs CLAUDE.md")

        pi_home = root / "pi-home"
        pi_home.mkdir()
        pi_env = clean_env(root / "pi-env", {"PI_HOME": str(pi_home), "SHENDU_URL": service_url})
        write_exec(Path(pi_env["PATH"].split(os.pathsep)[0]) / "pi", 'if [ "$1" = "mcp" ] && [ "$2" = "--help" ]; then echo "Usage: mcp add remove list get"; exit 0; fi\nif [ "$1" = "mcp" ]; then exit 0; fi\nexit 2\n')
        installed = run_json(binary, ["init", "--auto", "--json", "--agent", "pi", "--kind", "pi", "--cwd", str(project)], pi_env)
        assert installed["status"] == "restart_required" and installed["detection"]["adapter"] == "pi-extension", installed
        extension = pi_home / "extensions" / "shendu" / "index.ts"
        assert extension.is_file() and "{{" not in extension.read_text(encoding="utf-8"), "pi extension not rendered"
        assert (pi_home / "AGENTS.md").is_file()
        assert "mcp add shendu" in installed["install"]["description"], installed["install"]["description"]
        record("pi init writes the extension, registers MCP and installs AGENTS.md")
        record("DSH hooks bridge: real init mounts patch entry, preserves user config, idempotent")

        status = run_json(binary, ["service", "status", "--json", "--url", service_url], hermes_env)
        assert status["managed"] is True and status["health"]["compatible"] is True
        stopped = run_json(binary, ["service", "stop", "--json", "--url", service_url], hermes_env)
        assert stopped["stopped"] is True
        service_url = None
        record("owned service status and token-scoped stop")

        print(json.dumps({"passed": len(MATRIX), "matrix": MATRIX}, ensure_ascii=False, indent=2))
    finally:
        if service_url:
            try:
                clean = clean_env(root / "hermes")
                clean["HERMES_CONFIG"] = str(root / "hermes" / "hermes" / "config.yaml")
                subprocess.run([binary, "service", "stop", "--json", "--url", service_url], env=clean, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=15)
            except Exception:
                pass
        shutil.rmtree(root, ignore_errors=True)


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(f"FAIL onboarding matrix: {exc}", file=sys.stderr)
        raise

#!/usr/bin/env python3
"""Run the already-downloaded local stack; Ctrl+C or `stop` shuts it down.

Uses only Python's standard library. Downloads and system installation are
intentionally separate; missing binaries and occupied ports are explicit errors.
"""
import argparse
import fcntl
import json
import os
from pathlib import Path
import secrets
import signal
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
RUNTIME = ROOT / "work/phase3/native-stack"
TOOLS = ROOT / "work/phase3/tools"


def process_identity(pid):
    try:
        # Field 22; the executable name in parentheses can itself contain spaces.
        return Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()[19]
    except FileNotFoundError:
        return None


def stop_stack():
    state = RUNTIME / "supervisor.json"
    if not state.exists():
        print("No native stack started by this helper is running.")
        return
    owner = json.loads(state.read_text())
    if process_identity(owner["pid"]) != owner["identity"]:
        raise RuntimeError("saved supervisor is no longer running; no process was signalled")
    os.kill(owner["pid"], signal.SIGTERM)
    print("Shutdown requested for the native monitoring stack.")


def run_stack(external_exporter=False):
    RUNTIME.mkdir(parents=True, exist_ok=True)
    with (RUNTIME / "supervisor.lock").open("w") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as error:
            raise RuntimeError("this helper already has a stack running") from error
        binaries = {
            "exporter": ROOT / "bin/infraops-exporter",
            "prometheus": TOOLS / "prometheus-3.5.0.linux-amd64/prometheus",
            "alertmanager": TOOLS / "alertmanager-0.28.1.linux-amd64/alertmanager",
            "grafana": TOOLS / "grafana-12.1.1/bin/grafana",
        }
        for name, path in binaries.items():
            if not os.access(path, os.X_OK):
                raise RuntimeError(f"missing executable for {name}: {path}; see docs/MONITORING.md")
        for port in (9105, 9090, 9093, 3000):
            if external_exporter and port == 9105:
                continue
            with socket.socket() as sock:
                if sock.connect_ex(("127.0.0.1", port)) == 0:
                    raise RuntimeError(f"port {port} is in use; if you already run InfraOps on 9105, use --external-exporter")
        if external_exporter:
            with urllib.request.urlopen("http://127.0.0.1:9105/metrics", timeout=3) as response:
                if "infraops_node_collection_success" not in response.read().decode():
                    raise RuntimeError("port 9105 did not return InfraOps metrics")
        provisioning = RUNTIME / "provisioning"
        for kind in ("datasources", "dashboards"):
            (provisioning / kind).mkdir(parents=True, exist_ok=True)
            filename = "prometheus.yml" if kind == "datasources" else "infraops.yml"
            content = (ROOT / "monitoring/grafana/provisioning" / kind / filename).read_text()
            (provisioning / kind / filename).write_text(content.replace("/var/lib/grafana/dashboards", str(ROOT / "monitoring/grafana/dashboards")))
        env = dict(os.environ, GF_PATHS_HOME=str(TOOLS / "grafana-12.1.1"), GF_PATHS_DATA=str(RUNTIME / "grafana-data"), GF_PATHS_LOGS=str(RUNTIME / "grafana-logs"), GF_PATHS_PLUGINS=str(RUNTIME / "plugins"), GF_PATHS_PROVISIONING=str(provisioning), GF_SERVER_HTTP_ADDR="127.0.0.1", GF_SERVER_HTTP_PORT="3000", GF_AUTH_ANONYMOUS_ENABLED="true", GF_AUTH_ANONYMOUS_ORG_ROLE="Viewer", GF_AUTH_BASIC_ENABLED="false", GF_AUTH_DISABLE_LOGIN_FORM="true", GF_USERS_ALLOW_SIGN_UP="false", GF_SECURITY_ADMIN_PASSWORD=os.environ.get("GRAFANA_ADMIN_PASSWORD") or secrets.token_urlsafe(32), GF_ANALYTICS_REPORTING_ENABLED="false", GF_ANALYTICS_CHECK_FOR_UPDATES="false", GF_ANALYTICS_CHECK_FOR_PLUGIN_UPDATES="false", GF_PLUGINS_PREINSTALL_DISABLED="true")
        commands = {
            "exporter": [str(binaries["exporter"]), "--config", "configs/monitoring.yaml"],
            "alertmanager": [str(binaries["alertmanager"]), "--config.file=monitoring/alertmanager/alertmanager.yml", "--web.listen-address=127.0.0.1:9093", "--cluster.listen-address=", f"--storage.path={RUNTIME / 'alertmanager-data'}"],
            "prometheus": [str(binaries["prometheus"]), "--config.file=monitoring/prometheus/prometheus.yml", "--web.listen-address=127.0.0.1:9090", f"--storage.tsdb.path={RUNTIME / 'prometheus-data'}", "--storage.tsdb.retention.time=7d"],
            "grafana": [str(binaries["grafana"]), "server", "--homepath", str(TOOLS / "grafana-12.1.1")],
        }
        processes, logs = [], []
        state = RUNTIME / "supervisor.json"

        def shutdown(_signum, _frame):
            raise KeyboardInterrupt

        signal.signal(signal.SIGTERM, shutdown)
        try:
            state.write_text(json.dumps({"pid": os.getpid(), "identity": process_identity(os.getpid())}))
            for name, args in commands.items():
                if external_exporter and name == "exporter":
                    continue
                log = (RUNTIME / f"{name}.log").open("a")
                logs.append(log)
                processes.append(subprocess.Popen(args, cwd=ROOT, env=env if name == "grafana" else None, stdout=log, stderr=subprocess.STDOUT, start_new_session=True))
            endpoints = {"exporter": "http://127.0.0.1:9105/healthz", "prometheus": "http://127.0.0.1:9090/-/ready", "alertmanager": "http://127.0.0.1:9093/-/ready", "grafana": "http://127.0.0.1:3000/api/health"}
            deadline = time.monotonic() + 45
            for name, url in endpoints.items():
                while True:
                    if any(p.poll() is not None for p in processes):
                        raise RuntimeError(f"a service exited; inspect logs in {RUNTIME}")
                    try:
                        with urllib.request.urlopen(url, timeout=2):
                            break
                    except (OSError, urllib.error.HTTPError):
                        if time.monotonic() >= deadline:
                            raise RuntimeError(f"{name} readiness timed out; inspect {RUNTIME}")
                        time.sleep(0.5)
            print("Native stack ready: http://127.0.0.1:3000/d/infraops-overview/infraops", flush=True)
            print("Prometheus: http://127.0.0.1:9090 | Alertmanager: http://127.0.0.1:9093", flush=True)
            scope = "the three managed services; the existing exporter is left running" if external_exporter else "all four services"
            print("Ctrl+C stops " + scope + ". Logs/data: " + str(RUNTIME), flush=True)
            while True:
                if any(p.poll() is not None for p in processes):
                    raise RuntimeError(f"a service exited; inspect logs in {RUNTIME}")
                time.sleep(1)
        except KeyboardInterrupt:
            print("Stopping native stack...", flush=True)
        finally:
            for process in reversed(processes):
                if process.poll() is None:
                    process.terminate()
                    try:
                        process.wait(timeout=10)
                    except subprocess.TimeoutExpired:
                        process.kill()
                        process.wait()
            for log in logs:
                log.close()
            state.unlink(missing_ok=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("run", "stop"), nargs="?", default="run")
    parser.add_argument("--external-exporter", action="store_true", help="reuse an existing InfraOps exporter on port 9105; never stop it")
    args = parser.parse_args()
    try:
        stop_stack() if args.action == "stop" else run_stack(args.external_exporter)
    except (OSError, RuntimeError, ValueError) as error:
        print("error:", error, file=sys.stderr)
        sys.exit(1)

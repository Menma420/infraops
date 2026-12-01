#!/usr/bin/env python3
"""Exercise official native binaries without Docker or package installation.

Run after building bin/infraops-exporter and downloading the documented versions
into work/phase3/tools. Starts only this test's child processes; always stops them.
"""
import json
import os
from pathlib import Path
import secrets
import signal
import subprocess
import time
import urllib.error
import urllib.parse
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
WORK = ROOT / "work/phase3"
TOOLS = WORK / "tools"
RUNTIME = WORK / "runtime"
PROCESSES = []
LOGS = []
EVIDENCE = {}


def request(url, data=None):
    req = urllib.request.Request(url, data=data)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    with urllib.request.urlopen(req, timeout=3) as response:
        body = response.read().decode()
        return json.loads(body) if response.headers.get("Content-Type", "").startswith("application/json") else body


def wait_for(description, check, seconds=45):
    deadline = time.monotonic() + seconds
    last = None
    while time.monotonic() < deadline:
        try:
            result = check()
            if result:
                print("PASS", description, flush=True)
                return result
        except (OSError, ValueError, urllib.error.HTTPError) as error:
            last = str(error)
        time.sleep(1)
    raise RuntimeError(f"{description}: timeout; last error={last}")


def launch(name, args, env=None):
    log = (RUNTIME / f"{name}.log").open("w")
    LOGS.append(log)
    process = subprocess.Popen(args, cwd=ROOT, env=env, stdout=log, stderr=subprocess.STDOUT)
    PROCESSES.append(process)
    return process


def stop(process):
    if process.poll() is None:
        process.send_signal(signal.SIGTERM)
        try:
            process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


def query(expression, base="http://127.0.0.1:9090"):
    return request(base + "/api/v1/query?" + urllib.parse.urlencode({"query": expression}))["data"]["result"]


def main():
    RUNTIME.mkdir(parents=True, exist_ok=True)
    # Refuse to disturb an existing operator's stack on any of the four ports.
    import socket
    for port in (9105, 9090, 9093, 3000):
        with socket.socket() as sock:
            if sock.connect_ex(("127.0.0.1", port)) == 0:
                raise RuntimeError(f"port {port} is in use; stop that stack before this test")
    provisioning = RUNTIME / "provisioning"
    (provisioning / "datasources").mkdir(parents=True, exist_ok=True)
    (provisioning / "dashboards").mkdir(parents=True, exist_ok=True)
    (provisioning / "datasources/prometheus.yml").write_text((ROOT / "monitoring/grafana/provisioning/datasources/prometheus.yml").read_text())
    provider = (ROOT / "monitoring/grafana/provisioning/dashboards/infraops.yml").read_text()
    (provisioning / "dashboards/infraops.yml").write_text(provider.replace("/var/lib/grafana/dashboards", str(ROOT / "monitoring/grafana/dashboards")))
    grafana_home = TOOLS / "grafana-12.1.1"
    env = dict(os.environ, GF_PATHS_HOME=str(grafana_home), GF_PATHS_DATA=str(RUNTIME / "grafana-data"), GF_PATHS_LOGS=str(RUNTIME / "grafana-logs"), GF_PATHS_PLUGINS=str(RUNTIME / "plugins"), GF_PATHS_PROVISIONING=str(provisioning), GF_SERVER_HTTP_ADDR="127.0.0.1", GF_SERVER_HTTP_PORT="3000", GF_AUTH_ANONYMOUS_ENABLED="true", GF_AUTH_ANONYMOUS_ORG_ROLE="Viewer", GF_AUTH_BASIC_ENABLED="false", GF_AUTH_DISABLE_LOGIN_FORM="true", GF_USERS_ALLOW_SIGN_UP="false", GF_SECURITY_ADMIN_PASSWORD=secrets.token_urlsafe(32), GF_ANALYTICS_REPORTING_ENABLED="false", GF_ANALYTICS_CHECK_FOR_UPDATES="false", GF_ANALYTICS_CHECK_FOR_PLUGIN_UPDATES="false", GF_PLUGINS_PREINSTALL_DISABLED="true")
    exporter = launch("exporter-live", [str(ROOT / "bin/infraops-exporter"), "--config", "configs/monitoring.yaml"])
    wait_for("exporter /healthz", lambda: request("http://127.0.0.1:9105/healthz") == "ok\n")
    exposition = request("http://127.0.0.1:9105/metrics")
    if 'infraops_node_cpu_usage_percent{mode="linux",node="linux-01",os="linux",simulated="false"}' not in exposition:
        raise RuntimeError("real Linux CPU metric missing")
    check = subprocess.run([str(TOOLS / "prometheus-3.5.0.linux-amd64/promtool"), "check", "metrics"], input=exposition, text=True, capture_output=True)
    if check.returncode:
        raise RuntimeError("invalid exposition: " + check.stderr + check.stdout)
    EVIDENCE["exposition"] = "promtool check metrics: exit 0; real Linux + labelled simulation"
    EVIDENCE["initial_snapshot"] = request("http://127.0.0.1:9105/status")
    launch("alertmanager", [str(TOOLS / "alertmanager-0.28.1.linux-amd64/alertmanager"), "--config.file=monitoring/alertmanager/alertmanager.yml", "--web.listen-address=127.0.0.1:9093", "--cluster.listen-address=", f"--storage.path={RUNTIME / 'alertmanager-data'}"])
    launch("prometheus", [str(TOOLS / "prometheus-3.5.0.linux-amd64/prometheus"), "--config.file=monitoring/prometheus/prometheus.yml", "--web.listen-address=127.0.0.1:9090", f"--storage.tsdb.path={RUNTIME / 'prometheus-data'}", "--storage.tsdb.retention.time=7d"])
    launch("grafana", [str(grafana_home / "bin/grafana"), "server", "--homepath", str(grafana_home)], env)
    wait_for("Prometheus readiness", lambda: request("http://127.0.0.1:9090/-/ready"))
    wait_for("Alertmanager readiness", lambda: request("http://127.0.0.1:9093/-/ready"))
    EVIDENCE["scrape"] = wait_for("Prometheus scrape and real host metrics", lambda: query('infraops_node_cpu_usage_percent{node="linux-01",simulated="false"}'))
    if not query('up{job="infraops"}')[0]["value"][1] == "1":
        raise RuntimeError("exporter scrape down")
    EVIDENCE["rules"] = request("http://127.0.0.1:9090/api/v1/rules")
    wait_for("Grafana readiness", lambda: request("http://127.0.0.1:3000/api/health")["database"] == "ok")
    EVIDENCE["dashboard"] = wait_for("Grafana automatic dashboard provisioning", lambda: request("http://127.0.0.1:3000/api/dashboards/uid/infraops-overview"))
    proxy = "http://127.0.0.1:3000/api/datasources/proxy/uid/infraops-prometheus"
    EVIDENCE["grafana_data"] = wait_for("Grafana data source returns real host metrics", lambda: query('infraops_node_memory_usage_percent{node="linux-01",simulated="false"}', proxy))
    page = request("http://127.0.0.1:3000/d/infraops-overview/infraops")
    if "<html" not in page.lower():
        raise RuntimeError("Grafana dashboard page did not load")
    stop(exporter)
    demo = launch("exporter-demo", [str(ROOT / "bin/infraops-exporter"), "--config", "configs/monitoring-demo.yaml"])
    wait_for("deterministic simulation fixture ready", lambda: request("http://127.0.0.1:9105/healthz"))
    expr = 'ALERTS{alertname="InfraOpsHighCPU",node="windows-sim-01",alertstate="firing"}'
    EVIDENCE["cpu_firing"] = wait_for("Prometheus deterministic CPU alert firing", lambda: query(expr), 110)
    EVIDENCE["alertmanager_firing"] = wait_for("Alertmanager receives CPU alert", lambda: [a for a in request("http://127.0.0.1:9093/api/v2/alerts") if a["labels"].get("alertname") == "InfraOpsHighCPU" and a["labels"].get("node") == "windows-sim-01"], 40)
    EVIDENCE["webhook_firing"] = wait_for("Alertmanager routes firing notification to local webhook", lambda: [a for a in request("http://127.0.0.1:9105/alerts") if a["status"] == "firing" and any(item.get("labels", {}).get("alertname") == "InfraOpsHighCPU" for item in a["alerts"])], 40)
    stop(demo)
    launch("exporter-recovered", [str(ROOT / "bin/infraops-exporter"), "--config", "configs/monitoring.yaml"])
    wait_for("recovery exporter ready", lambda: request("http://127.0.0.1:9105/healthz"))
    wait_for("Prometheus CPU alert resolved", lambda: not query(expr), 50)
    wait_for("Alertmanager CPU alert no longer active", lambda: not [a for a in request("http://127.0.0.1:9093/api/v2/alerts") if a["labels"].get("alertname") == "InfraOpsHighCPU" and a["labels"].get("node") == "windows-sim-01"], 50)
    EVIDENCE["webhook_resolved"] = wait_for("Alertmanager routes resolved notification", lambda: [a for a in request("http://127.0.0.1:9105/alerts") if a["status"] == "resolved" and any(item.get("labels", {}).get("alertname") == "InfraOpsHighCPU" for item in a["alerts"])], 50)
    EVIDENCE["runtime"] = "native binaries; Docker engine unavailable; no container runtime claim"
    (WORK / "evidence.json").write_text(json.dumps(EVIDENCE, indent=2))


if __name__ == "__main__":
    try:
        main()
    finally:
        for process in reversed(PROCESSES):
            stop(process)
        for log in LOGS:
            log.close()

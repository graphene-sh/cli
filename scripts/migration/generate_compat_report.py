#!/usr/bin/env python3
"""Generate Graphene migration compatibility report and recommended manifest."""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
from pathlib import Path
from typing import Any


DEFAULT_GENERATED_AT = "2026-01-01T00:00:00Z"
ALLOWED_ENVIRONMENTS = {"preview", "production", "staging"}
SECRET_KEY_PATTERN = re.compile(r"(?i)(token|secret|password|api[_-]?key)")
ADAPTERS = {"fastapi", "vllm", "comfyui", "custom_worker", "unknown"}


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Generate migration compatibility report and deploy-ready manifest."
    )
    parser.add_argument("--legacy-config", required=True, help="path to legacy service config JSON")
    parser.add_argument("--manifest-out", required=True, help="output path for deploy manifest JSON")
    parser.add_argument("--report-out", required=True, help="output path for compatibility report JSON")
    parser.add_argument(
        "--generated-at",
        default=os.environ.get("GRAPHENE_MIGRATION_REPORT_GENERATED_AT", DEFAULT_GENERATED_AT),
        help="RFC3339 timestamp for report determinism",
    )
    parser.add_argument(
        "--fail-on-blocker",
        action="store_true",
        help="return non-zero when blocker checks are detected",
    )
    return parser.parse_args()


def _normalized_env(env_map: Any) -> dict[str, str]:
    if not isinstance(env_map, dict):
        return {}
    normalized: dict[str, str] = {}
    for key, value in sorted(env_map.items()):
        normalized[str(key).strip()] = str(value).strip()
    return normalized


def _digest_legacy(legacy: dict[str, Any]) -> str:
    canonical = json.dumps(
        {
            "runtimeImage": str(legacy.get("runtimeImage", "")).strip(),
            "entrypoint": str(legacy.get("entrypoint", "")).strip(),
            "environment": str(legacy.get("environment", "")).strip(),
            "env": _normalized_env(legacy.get("env", {})),
        },
        separators=(",", ":"),
        sort_keys=True,
    )
    return hashlib.sha256(canonical.encode("utf-8")).hexdigest()


def _check(
    checks: list[dict[str, Any]],
    *,
    check_id: str,
    category: str,
    severity: str,
    result: str,
    message: str,
    suggested_action: str | None = None,
) -> None:
    check: dict[str, Any] = {
        "id": check_id,
        "category": category,
        "severity": severity,
        "result": result,
        "message": message,
    }
    if suggested_action:
        check["suggestedAction"] = suggested_action
    checks.append(check)


def _infer_adapter(legacy: dict[str, Any], env_map: dict[str, str]) -> tuple[str, list[str]]:
    entrypoint = str(legacy.get("entrypoint", "")).strip().lower()
    runtime_image = str(legacy.get("runtimeImage", "")).strip().lower()
    command = str(legacy.get("command", "")).strip().lower()
    signals: list[str] = []

    def signal(name: str) -> None:
        if name not in signals:
            signals.append(name)

    combined = " ".join([entrypoint, runtime_image, command])
    if "vllm" in combined or "openai.api_server" in combined:
        signal("contains-vllm")
        return "vllm", signals
    if "comfyui" in combined or "main.py --listen" in combined:
        signal("contains-comfyui")
        return "comfyui", signals
    if "fastapi" in combined or "uvicorn" in combined:
        signal("contains-fastapi")
        return "fastapi", signals

    if runtime_image.endswith("fastapi") or "fastapi" in runtime_image:
        signal("runtime-image-fastapi")
        return "fastapi", signals

    if entrypoint:
        signal("entrypoint-present")
        if any(k in env_map for k in ("MODEL_NAME", "MODEL_ID")):
            signal("model-name-env-present")
        return "custom_worker", signals

    return "unknown", signals


def _add_adapter_checks(
    checks: list[dict[str, Any]],
    *,
    legacy: dict[str, Any],
    env_map: dict[str, str],
    adapter: str,
    adapter_signals: list[str],
) -> None:
    if adapter not in ADAPTERS:
        adapter = "unknown"

    _check(
        checks,
        check_id=f"adapter-inference-{adapter}",
        category="adapter_policy",
        severity="info" if adapter != "unknown" else "warning",
        result="pass" if adapter != "unknown" else "warn",
        message=(
            f"Inferred migration adapter: `{adapter}` "
            f"(signals: {', '.join(adapter_signals) if adapter_signals else 'none'})."
        ),
        suggested_action=(
            None
            if adapter != "unknown"
            else "Provide explicit adapter hint or deterministic startup command."
        ),
    )

    entrypoint = str(legacy.get("entrypoint", "")).strip()
    port = legacy.get("port")
    port_value = int(port) if isinstance(port, int) else None

    if adapter == "fastapi":
        _check(
            checks,
            check_id="adapter-fastapi-entrypoint-http-server",
            category="adapter_policy",
            severity="info",
            result="pass",
            message="FastAPI adapter path detected with HTTP-style startup.",
        )
        if port_value in {8000, 8080}:
            _check(
                checks,
                check_id="adapter-fastapi-port-binding-declared",
                category="adapter_policy",
                severity="info",
                result="pass",
                message=f"FastAPI port binding is declared ({port_value}).",
            )
        else:
            _check(
                checks,
                check_id="adapter-fastapi-port-binding-missing",
                category="adapter_policy",
                severity="warning",
                result="warn",
                message="FastAPI adapter expected explicit port declaration (8000/8080 recommended).",
                suggested_action="Set `port` in legacy config and ensure container listens on it.",
            )
        return

    if adapter == "vllm":
        if "MODEL_NAME" in env_map or "MODEL_ID" in env_map:
            _check(
                checks,
                check_id="adapter-vllm-model-source-declared",
                category="adapter_policy",
                severity="info",
                result="pass",
                message="vLLM model source appears declared in environment.",
            )
        else:
            _check(
                checks,
                check_id="adapter-vllm-model-source-missing",
                category="adapter_policy",
                severity="warning",
                result="warn",
                message="vLLM adapter expected model source declaration (`MODEL_NAME` or `MODEL_ID`).",
                suggested_action="Declare model source env key for deterministic startup.",
            )
        if "VLLM_GPU_MEMORY_UTILIZATION" in env_map:
            _check(
                checks,
                check_id="adapter-vllm-gpu-memory-budget-declared",
                category="adapter_policy",
                severity="info",
                result="pass",
                message="vLLM GPU memory utilization budget is declared.",
            )
        else:
            _check(
                checks,
                check_id="adapter-vllm-gpu-memory-budget-missing",
                category="adapter_policy",
                severity="warning",
                result="warn",
                message="vLLM adapter missing GPU memory utilization hint.",
                suggested_action="Set `VLLM_GPU_MEMORY_UTILIZATION` for predictable memory behavior.",
            )
        return

    if adapter == "comfyui":
        if "WORKFLOW_PATH" in env_map:
            _check(
                checks,
                check_id="adapter-comfyui-workflow-path-declared",
                category="adapter_policy",
                severity="info",
                result="pass",
                message="ComfyUI workflow path is declared.",
            )
        else:
            _check(
                checks,
                check_id="adapter-comfyui-workflow-path-missing",
                category="adapter_policy",
                severity="warning",
                result="warn",
                message="ComfyUI adapter missing workflow path declaration.",
                suggested_action="Set `WORKFLOW_PATH` to a deterministic workflow location.",
            )
        if "ASSET_MOUNT_PATH" in env_map:
            _check(
                checks,
                check_id="adapter-comfyui-asset-mount-declared",
                category="adapter_policy",
                severity="info",
                result="pass",
                message="ComfyUI asset mount path is declared.",
            )
        else:
            _check(
                checks,
                check_id="adapter-comfyui-asset-mount-missing",
                category="adapter_policy",
                severity="warning",
                result="warn",
                message="ComfyUI adapter missing asset mount declaration.",
                suggested_action="Set `ASSET_MOUNT_PATH` for deterministic model/workflow asset access.",
            )
        return

    if adapter == "custom_worker":
        if entrypoint:
            _check(
                checks,
                check_id="adapter-custom-worker-entrypoint-declared",
                category="adapter_policy",
                severity="info",
                result="pass",
                message="Custom worker entrypoint is declared.",
            )
        else:
            _check(
                checks,
                check_id="adapter-custom-worker-entrypoint-missing",
                category="adapter_policy",
                severity="blocker",
                result="fail",
                message="Custom worker entrypoint is missing.",
                suggested_action="Declare explicit entrypoint for worker startup.",
            )
        if "HEALTHCHECK_PATH" not in env_map:
            _check(
                checks,
                check_id="adapter-custom-worker-healthcheck-missing",
                category="adapter_policy",
                severity="warning",
                result="warn",
                message="Custom worker healthcheck path is not declared.",
                suggested_action="Set `HEALTHCHECK_PATH` for integration/runtime readiness checks.",
            )
        else:
            _check(
                checks,
                check_id="adapter-custom-worker-healthcheck-declared",
                category="adapter_policy",
                severity="info",
                result="pass",
                message="Custom worker healthcheck path is declared.",
            )
        return

    _check(
        checks,
        check_id="adapter-unresolved-manual-review-required",
        category="adapter_policy",
        severity="warning" if entrypoint else "blocker",
        result="warn" if entrypoint else "fail",
        message="Adapter is unresolved from current legacy signals.",
        suggested_action="Provide adapter hint and deterministic startup path before deploy.",
    )


def build_report_and_manifest(legacy: dict[str, Any], generated_at: str) -> tuple[dict[str, Any], dict[str, Any]]:
    checks: list[dict[str, Any]] = []

    required_keys = ["serviceName", "runtimeImage", "entrypoint", "environment", "env"]
    for key in required_keys:
        if key not in legacy:
            _check(
                checks,
                check_id=f"missing-{key}",
                category="config_gap",
                severity="blocker",
                result="fail",
                message=f"Required legacy key is missing: {key}",
                suggested_action=f"Add `{key}` to the legacy config.",
            )
        elif str(legacy[key]).strip() == "":
            _check(
                checks,
                check_id=f"empty-{key}",
                category="config_gap",
                severity="blocker",
                result="fail",
                message=f"Required legacy key is empty: {key}",
                suggested_action=f"Set a non-empty value for `{key}`.",
            )

    environment = str(legacy.get("environment", "")).strip()
    if environment and environment not in ALLOWED_ENVIRONMENTS:
        _check(
            checks,
            check_id="unsupported-environment",
            category="config_gap",
            severity="blocker",
            result="fail",
            message=f"Unsupported environment `{environment}`.",
            suggested_action="Use one of: preview, staging, production.",
        )

    runtime_image = str(legacy.get("runtimeImage", "")).strip()
    if runtime_image:
        if runtime_image.endswith(":latest") or ":" not in runtime_image:
            _check(
                checks,
                check_id="runtime-image-not-pinned",
                category="runtime_mismatch",
                severity="warning",
                result="warn",
                message="Runtime image is not pinned to an immutable version tag.",
                suggested_action="Use a stable immutable image tag instead of `latest`.",
            )
        else:
            _check(
                checks,
                check_id="runtime-image-pinned",
                category="runtime_mismatch",
                severity="info",
                result="pass",
                message="Runtime image tag appears pinned.",
            )

    entrypoint = str(legacy.get("entrypoint", "")).strip()
    if entrypoint:
        lowered = entrypoint.lower()
        if "bash -c" in lowered or "sh -c" in lowered:
            _check(
                checks,
                check_id="entrypoint-shell-wrapper",
                category="startup_path",
                severity="warning",
                result="warn",
                message="Entrypoint uses shell wrapper and may hide startup failures.",
                suggested_action="Use direct process entrypoint (e.g. `python -m app.server`).",
            )
        else:
            _check(
                checks,
                check_id="entrypoint-direct",
                category="startup_path",
                severity="info",
                result="pass",
                message="Entrypoint appears direct and deterministic.",
            )

    env_map = _normalized_env(legacy.get("env", {}))
    adapter, adapter_signals = _infer_adapter(legacy, env_map)
    _add_adapter_checks(
        checks,
        legacy=legacy,
        env_map=env_map,
        adapter=adapter,
        adapter_signals=adapter_signals,
    )
    secret_keys = sorted([k for k in env_map if SECRET_KEY_PATTERN.search(k)])
    if secret_keys:
        _check(
            checks,
            check_id="env-secret-keys-detected",
            category="security_risk",
            severity="warning",
            result="warn",
            message=f"Potential secret-like env keys detected: {', '.join(secret_keys)}.",
            suggested_action="Move secrets to managed secret store before migration.",
        )
    else:
        _check(
            checks,
            check_id="env-secret-keys-clear",
            category="security_risk",
            severity="info",
            result="pass",
            message="No obvious secret-like env keys detected.",
        )

    if not legacy.get("dependencyLockDigest"):
        _check(
            checks,
            check_id="dependency-lock-missing",
            category="dependency_risk",
            severity="warning",
            result="warn",
            message="dependencyLockDigest is missing; dependency reproducibility is reduced.",
            suggested_action="Provide dependency lock digest for reproducible builds.",
        )
    else:
        _check(
            checks,
            check_id="dependency-lock-present",
            category="dependency_risk",
            severity="info",
            result="pass",
            message="dependencyLockDigest is present.",
        )

    blockers = sum(1 for c in checks if c["severity"] == "blocker")
    warnings = sum(1 for c in checks if c["severity"] == "warning")
    if blockers > 0:
        status = "fail"
    elif warnings > 0:
        status = "warn"
    else:
        status = "pass"

    digest = _digest_legacy(legacy)
    manifest = {
        "projectName": str(legacy.get("serviceName", "")).strip(),
        "environment": environment or "preview",
        "artifactDigest": f"sha256:{digest}",
        "runtimeProfileHash": f"rp:v1:{digest}",
        "entrypoint": entrypoint,
        "migrationMode": "compatibility",
        "compatibilityStatus": status,
    }

    report = {
        "reportVersion": "v1",
        "generatedAt": generated_at,
        "adapter": adapter,
        "adapterSignals": adapter_signals,
        "source": {
            "serviceName": str(legacy.get("serviceName", "")).strip(),
            "runtimeImage": runtime_image,
            "entrypoint": entrypoint,
            "environment": environment,
        },
        "summary": {
            "status": status,
            "blockers": blockers,
            "warnings": warnings,
            "checksTotal": len(checks),
        },
        "checks": checks,
        "recommendedManifest": manifest,
    }
    return report, manifest


def write_json(path: str, payload: dict[str, Any]) -> None:
    output_path = Path(path)
    output_path.parent.mkdir(parents=True, exist_ok=True)
    output_path.write_text(json.dumps(payload, indent=2) + "\n", encoding="utf-8")


def main() -> int:
    args = parse_args()

    legacy_path = Path(args.legacy_config)
    legacy = json.loads(legacy_path.read_text(encoding="utf-8"))

    report, manifest = build_report_and_manifest(legacy, args.generated_at)
    write_json(args.report_out, report)
    write_json(args.manifest_out, manifest)

    if args.fail_on_blocker and report["summary"]["blockers"] > 0:
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

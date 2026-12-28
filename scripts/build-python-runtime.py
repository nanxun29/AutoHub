#!/usr/bin/env python3
"""
Build the embedded Android arm64-v8a Python 3.13 runtime for AutoHub APK.

Downloads the prebuilt CPython 3.13 + stdlib + maafw + numpy core from
Aliothmoon/MaaAgentCoreAndroid, overlays common MFW agent dependencies
(pillow, loguru, pyyaml, requests) plus an Android _multiprocessing shim,
and writes:
  - android/app/src/main/assets/python-runtime.tar.gz
  - android/app/src/main/assets/python-runtime.version
"""
from __future__ import annotations

import os
import shutil
import subprocess
import sys
import tarfile
import tempfile
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CACHE_DIR = ROOT / ".cache" / "python-runtime"
ASSETS_DIR = ROOT / "android" / "app" / "src" / "main" / "assets"
JNILIBS_DIR = ROOT / "android" / "app" / "src" / "main" / "jniLibs" / "arm64-v8a"

CORE_REPO = "Aliothmoon/MaaAgentCoreAndroid"
CORE_TAG = "3.13.15-maafw5.16.1"
CORE_ASSET = "agent-core-3.13.15-arm64-v8a.tar.gz"
CORE_URL = f"https://github.com/{CORE_REPO}/releases/download/{CORE_TAG}/{CORE_ASSET}"
RUNTIME_VERSION = f"{CORE_TAG}-autohub2"

EXTRA_PACKAGES = [
    "pillow==11.0.0",
    "loguru",
    "pyyaml",
    "requests",
    "typing_extensions",
]

MULTIPROCESSING_SHIM = '''"""Android single-process _multiprocessing shim (for loguru enqueue etc.)."""
import threading

SEM_VALUE_MAX = 2**31 - 1
_RECURSIVE_MUTEX = 0
_SEMAPHORE = 1


class SemLock:
    SEM_VALUE_MAX = SEM_VALUE_MAX

    def __init__(self, kind, value, maxvalue, name, unlink):
        self.kind = kind
        self.maxvalue = maxvalue
        self.name = None if unlink else name
        self.handle = id(self)
        self._cond = threading.Condition(threading.Lock())
        self._value = value
        self._owner = None
        self._depth = 0

    def acquire(self, block=True, timeout=None):
        me = threading.get_ident()
        with self._cond:
            if self.kind == _RECURSIVE_MUTEX and self._owner == me:
                self._depth += 1
                return True
            if self._value <= 0:
                if not block:
                    return False
                ok = self._cond.wait_for(lambda: self._value > 0, timeout=timeout)
                if not ok:
                    return False
            self._value -= 1
            if self.kind == _RECURSIVE_MUTEX:
                self._owner = me
                self._depth = 1
            return True

    def release(self):
        with self._cond:
            if self.kind == _RECURSIVE_MUTEX:
                self._depth -= 1
                if self._depth > 0:
                    return
                self._owner = None
            self._value += 1
            self._cond.notify()

    def _is_mine(self):
        return self._owner == threading.get_ident()

    def _get_value(self):
        return self._value

    def _is_zero(self):
        return self._value == 0

    def _count(self):
        return self._depth

    def __enter__(self):
        self.acquire()
        return self

    def __exit__(self, *args):
        self.release()


def sem_unlink(name):
    return None
'''


def download_core() -> Path:
    CACHE_DIR.mkdir(parents=True, exist_ok=True)
    target = CACHE_DIR / f"{CORE_TAG}-{CORE_ASSET}"
    if target.is_file() and target.stat().st_size > 1_000_000:
        print(f"Using cached Python core: {target}")
        return target
    part = target.with_suffix(".part")
    print(f"Downloading {CORE_URL} ...")
    urllib.request.urlretrieve(CORE_URL, part)
    part.replace(target)
    return target


def install_extra_packages(site_packages: Path) -> None:
    site_packages.mkdir(parents=True, exist_ok=True)
    cmd = [
        sys.executable, "-m", "pip", "install",
        "--target", str(site_packages),
        "--platform", "android_21_arm64_v8a",
        "--platform", "linux_aarch64",
        "--python-version", "3.13",
        "--implementation", "cp",
        "--only-binary=:all:",
        "--no-compile",
        "--extra-index-url", "https://chaquo.com/pypi-13.1/",
        "--extra-index-url", "https://chaquo.com/pypi-upstream/",
        *EXTRA_PACKAGES,
    ]
    print("Installing extra Android packages:", " ".join(EXTRA_PACKAGES))
    res = subprocess.run(cmd, check=False)
    if res.returncode != 0:
        # Fallback: install pure-python packages individually so one unavailable wheel doesn't break the build.
        for pkg in EXTRA_PACKAGES:
            subprocess.run([
                sys.executable, "-m", "pip", "install",
                "--target", str(site_packages),
                "--platform", "android_21_arm64_v8a",
                "--python-version", "3.13",
                "--only-binary=:all:",
                "--no-deps",
                "--no-compile",
                "--extra-index-url", "https://chaquo.com/pypi-13.1/",
                "--extra-index-url", "https://chaquo.com/pypi-upstream/",
                pkg,
            ], check=False)


def main() -> None:
    ASSETS_DIR.mkdir(parents=True, exist_ok=True)
    JNILIBS_DIR.mkdir(parents=True, exist_ok=True)
    stale_gz = ASSETS_DIR / "python-runtime.tar.gz"
    if stale_gz.exists():
        stale_gz.unlink()
    out_tar = ASSETS_DIR / "python-runtime.pypack"
    out_ver = ASSETS_DIR / "python-runtime.version"
    out_exec = JNILIBS_DIR / "libpython3_exec.so"
    if (
        out_tar.is_file()
        and out_ver.is_file()
        and out_exec.is_file()
        and out_ver.read_text(encoding="utf-8").strip() == RUNTIME_VERSION
    ):
        print(f"Python runtime already up to date ({RUNTIME_VERSION})")
        return

    core_tar = download_core()
    with tempfile.TemporaryDirectory(prefix="autohub-py-") as tmp:
        stage = Path(tmp) / "runtime"
        stage.mkdir(parents=True, exist_ok=True)
        with tarfile.open(core_tar, "r:gz") as tf:
            tf.extractall(stage, filter="data")

        # Normalize top-level arm64-v8a/bundle wrapper if present.
        bundle_root = stage
        for candidate in (stage / "arm64-v8a" / "bundle", stage / "bundle"):
            if candidate.is_dir() and (candidate / "bin" / "python3").is_file():
                bundle_root = candidate
                break

        py_bin = bundle_root / "bin" / "python3"
        if not py_bin.is_file():
            raise RuntimeError(f"python3 executable not found under {bundle_root}")

        # Install python3 ELF and core libpython shared libraries into jniLibs/arm64-v8a
        # so Android 10+ (targetSdk >= 29 SELinux W^X) permits execve from nativeLibraryDir.
        shutil.copy2(py_bin, out_exec)
        py_lib_dir = bundle_root / "prefix" / "lib"
        if py_lib_dir.is_dir():
            for lib_name in (
                "libpython3.13.so",
                "libpython3.so",
                "libcrypto_python.so",
                "libssl_python.so",
                "libsqlite3_python.so",
            ):
                src_lib = py_lib_dir / lib_name
                if src_lib.is_file():
                    shutil.copy2(src_lib, JNILIBS_DIR / lib_name)

        # Locate site-packages inside extracted bundle
        site_candidates = list(bundle_root.rglob("site-packages"))
        site_packages = site_candidates[0] if site_candidates else (bundle_root / "site-packages")
        install_extra_packages(site_packages)

        # Write Android _multiprocessing shim
        (site_packages / "_multiprocessing.py").write_text(MULTIPROCESSING_SHIM, encoding="utf-8")

        # Prune __pycache__ and tests to keep APK compact
        for junk in list(bundle_root.rglob("__pycache__")):
            shutil.rmtree(junk, ignore_errors=True)
        for dist_info in list(site_packages.glob("*.dist-info")):
            shutil.rmtree(dist_info, ignore_errors=True)

        part_tar = out_tar.with_suffix(".part")
        with tarfile.open(part_tar, "w:gz", compresslevel=6) as tf:
            for item in sorted(bundle_root.rglob("*")):
                rel = item.relative_to(bundle_root)
                tf.add(item, arcname=str(rel), recursive=False)
        part_tar.replace(out_tar)
        out_ver.write_text(RUNTIME_VERSION, encoding="utf-8")
        size_mb = out_tar.stat().st_size / (1024 * 1024)
        print(f"Built {out_tar} ({size_mb:.1f} MiB, version {RUNTIME_VERSION}) + {out_exec.name}")


if __name__ == "__main__":
    main()

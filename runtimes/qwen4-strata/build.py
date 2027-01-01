"""Build a private Metal worker for the Go Qwen4 Harness, without updating Strata."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys


VERSION = "0.1.89-metal"
# The optimized M2 source has local QSA, FP16, and command submission changes.
# Pin the inputs to the experiment independently of the engine's version string.
QSA = "metal/kernels/qsa.metal"
Q6_XL = "qwen4-35b-a3b-ud-q6_k_xl"
MOE = "metal/kernels/moe_mm.metal"
MOE_SHA = "8efa211a0eaae9d05d8a51d83b5d62cf81419179e92b510834021087b44d6a81"
PINS = {
    "src/program/generate.cpp": "3a88836544b7a409139a55a628835fc1553c52cc1146963ef0171fcb9a8d1479",
    "src/prefill/prefill.cpp": "b7485cf713c7a8c00df0be9cfe1f6ca5954d6753ae6d5f7818399ffaf01485f2",
    "metal/src/engine/window.cpp": "ea36a35feb2d48ae67f4d9bcfe516a668daf5e555f306b3f518898b6e76f9926",
    "metal/src/engine/prompt_chain.inc": "4d586dfebf33b7d908b21c81ea0a674ee163c03423c709426b392eb29a09a050",
    "metal/src/mtl_rt.h": "f26f2956fcbdb575de1eddc7984aa787b44a8e98aa98abc6efab65fe3e58656b",
    "metal/src/mtl_rt.mm": "9b4acf6b634e87ba5a257bfa92112e17ba25aa2c3d0e98e9c883592317ce4349",
    QSA: "2c88c993b8c5f90057068dbbc6a8dfff60d3794d2bfb7d68abf9e0737c0a8a89",
}


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def verify_source(engine):
    for name, expected in PINS.items():
        if digest(engine / name) != expected:
            raise ValueError(f"unsupported M2 source at {name}")


def verify_tree(root):
    manifest = root / "SHA256SUMS"
    seen = set()
    for line in manifest.read_text().splitlines():
        expected, name = line.split("  ", 1)
        path = root / name
        if (name in seen or path.resolve() != path or not path.is_relative_to(root)
                or not path.is_file() or digest(path) != expected):
            raise ValueError(f"bundle mismatch at {name}")
        seen.add(name)
    files = {str(p.relative_to(root)) for p in root.rglob("*")
             if p.is_file() and p != manifest and p.name != ".DS_Store"}
    if seen != files or not {"strata", "metal/m2/manifest.json", QSA} <= seen:
        raise ValueError("incomplete M2 bundle")
    return digest(manifest)


def worker_profile(base, exe, pp_layers=0):
    # Do not inherit chat service addresses, logging destinations or server state.
    keys = ("arch", "backend", "model_name", "cwd", "tokenizer", "qwen4_mtp",
            "qwen4_mtp_mode", "qwen4_mtp_spec", "args", "env")
    result = {k: base[k] for k in keys}
    vision = base.get("vision")
    paths = ("exe", "mmproj", "model")
    if (not isinstance(vision, dict) or vision.get("gpu") is not True
            or not all(isinstance(vision.get(k), str) and Path(vision[k]).is_absolute()
                       for k in paths)):
        raise ValueError("expected a Strata GPU vision profile with absolute paths")
    result["vision"] = {k: vision[k] for k in (*paths, "gpu", "max_tokens", "min_tokens")
                        if k in vision}
    if (result["arch"] != "qwen4exp_q4_lite" or result["backend"] != "metal"
            or result["qwen4_mtp_mode"] != "on" or result["qwen4_mtp_spec"] != 4
            or result["env"].get("STRATA_METAL_F16") != "1"
            or result["env"].get("STRATA_KQP_METAL") != "1"):
        raise ValueError("expected the Qwen4 M2 Metal FP16 MTP4 profile")
    env = dict(result["env"])
    # Resolve Metal sources beside the private executable, even when the
    # original profile selected an external kernel directory.
    env.pop("STRATA_METAL_KERNELS", None)
    if result["model_name"] == Q6_XL:
        for key in ("STRATA_METAL_XS16", "STRATA_METAL_XS_DIRECT", "STRATA_METAL_M2_RAGGED"):
            env.pop(key, None)
        # XS_PREFILL selects the resident M2 tile library, including Q6_K.
        env.update(STRATA_METAL_XS_PREFILL="2", STRATA_METAL_M2_AOT="1",
                   STRATA_PROMPT_GU_TG="16,128,2", STRATA_PROMPT_DN_TG="16,128,2")
    if not 0 <= pp_layers <= 40 or "STRATA_METAL_PP_LAYERS" in env:
        raise ValueError("select a base profile and a group size from 0 through 40")
    if pp_layers:
        if "STRATA_PROMPT_KPROF" in env or env.get("STRATA_METAL_PROMPT") == "window":
            raise ValueError("interruptible prefill requires the unprofiled prompt chain")
        env["STRATA_METAL_PP_LAYERS"] = str(pp_layers)
    return dict(result, exe=str(exe), env=env)


def stage_resources(engine, bundle, output, rebuild_metal=False):
    ignore = shutil.ignore_patterns(".DS_Store", "m2") if rebuild_metal else shutil.ignore_patterns(".DS_Store")
    for name in ("metal", "licenses"):
        shutil.copytree(bundle / name, output / name, ignore=ignore)
    if rebuild_metal:
        shutil.copy2(engine / MOE, output / MOE)
    # Strata #10821: qsa_score_t must read the FP16 keys written by qsa_prep.
    # The installed bundle can have a valid manifest but an older shader.
    shutil.copy2(engine / QSA, output / QSA)
    if digest(output / QSA) != PINS[QSA]:
        raise ValueError("unexpected staged QSA kernel")


def compile_metal(tool, work, output):
    staging = work / "aot"
    subprocess.run([sys.executable, tool, output, staging, "--src", work / "engine",
                    "--build", work / "obj"], check=True)
    manifest = staging / "manifest.json"
    entries = json.loads(manifest.read_text())
    dest = output / "metal" / "m2"
    dest.mkdir()
    for name in ("prompt", "decode"):
        entry = entries[name]
        key = digest(staging / (name + ".metal"))
        lib = staging / (key + ".metallib")
        if key != entry["msl"] or digest(lib) != entry["library"]:
            raise ValueError(f"wrong Metal library for {name}")
        shutil.copy2(lib, dest)
    shutil.copy2(manifest, dest)


def build(source, metal_cpp, profile, work, output, pp_layers=0, metal_aot=None):
    base = json.loads(profile.read_text())
    original = Path(base["exe"])
    if not original.is_absolute() or original.name != "strata":
        raise ValueError("expected an absolute path to the Strata executable")
    bundle = original.resolve().parent
    for dest in (work, output):
        for origin in (source, metal_cpp, bundle, profile.parent):
            if dest.is_relative_to(origin):
                raise ValueError("place output and work outside the inputs")
        if dest.exists():
            raise FileExistsError(dest)
    if output.is_relative_to(work) or work.is_relative_to(output):
        raise ValueError("work and output must be separate")
    if any((p / ".git").exists() for p in output.parents):
        raise ValueError("select a private output outside version control")

    exe = output / "strata"
    selected = worker_profile(base, exe, pp_layers)
    q6 = selected["model_name"] == Q6_XL
    if q6 != (metal_aot is not None):
        raise ValueError("supply --metal-aot only and always for UD-Q6_K_XL")
    verify_source(source / "engine")
    original_manifest = verify_tree(bundle)
    work.mkdir(parents=True)
    engine = work / "engine"
    shutil.copytree(source / "engine", engine)
    shutil.copytree(source / "terminal" / "ref", work / "terminal" / "ref")
    shutil.copytree(source / "terminal" / "data", work / "terminal" / "data")
    verify_source(engine)
    here = Path(__file__).resolve().parent
    if q6:
        if digest(engine / MOE) != MOE_SHA:
            raise ValueError("unsupported M2 Q6_K kernel")
        subprocess.run(["patch", "-t", "-F", "0", "-p1", "-i", here / "q6-xl.patch"],
                       cwd=engine, check=True)
    if pp_layers:
        subprocess.run(["patch", "-t", "-F", "0", "-p1", "-i", here / "prefill.patch"],
                       cwd=engine, check=True)
        shutil.copyfile(here / "wa_prefill.hpp", engine / "include" / "wa_prefill.hpp")
    obj = work / "obj"
    subprocess.run(["cmake", "-S", engine / "metal", "-B", obj, "-G", "Ninja",
                    "-DCMAKE_BUILD_TYPE=Release", f"-DMETAL_CPP_DIR={metal_cpp}",
                    f"-DSTRATA_METAL_VERSION={VERSION}", "-DSTRATA_GEOMETRY=q4_lite",
                    "-DSTRATA_WINDOW_MAX_T=64"], check=True)
    subprocess.run(["cmake", "--build", obj, "--parallel", "6", "--target", "strata"], check=True)

    output.mkdir(parents=True)
    shutil.copy2(obj / "strata", exe)
    stage_resources(engine, bundle, output, rebuild_metal=q6)
    if q6:
        compile_metal(metal_aot, work, output)
    subprocess.run(["codesign", "--verify", exe], check=True)
    for flag, expected in (("--version", "strata " + VERSION), ("--geometry", "q4_lite")):
        if subprocess.check_output([exe, flag], text=True).strip() != expected:
            raise ValueError(f"unexpected worker {flag}")
    report = {"variant": "interruptible" if pp_layers else "baseline", "ppLayers": pp_layers,
              "baseBundleSha256": original_manifest, "qsaKernelSha256": digest(output / QSA),
              "baseExecutableSha256": digest(original), "baseProfileSha256": digest(profile),
              "executableSha256": digest(exe), "version": VERSION}
    if q6:
        report.update(model=Q6_XL, moeKernelSha256=digest(output / MOE),
                      q6PatchSha256=digest(here / "q6-xl.patch"),
                      metalManifestSha256=digest(output / "metal/m2/manifest.json"))
    (output / "build.json").write_text(json.dumps(report, indent=2) + "\n")
    (output / "profile.json").write_text(json.dumps(selected, indent=2) + "\n")
    files = sorted(p for p in output.rglob("*") if p.is_file())
    (output / "SHA256SUMS").write_text("".join(f"{digest(p)}  {p.relative_to(output)}\n" for p in files))
    verify_tree(output)
    print(json.dumps(report))


if __name__ == "__main__":
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--metal-aot", type=lambda p: Path(p).resolve(),
                        help="trusted M2 metal_aot.py for the UD-Q6_K_XL worker")
    parser.add_argument("--pp-layers", type=int, default=0,
                        help="Metal layers per submission (1..40), 0 builds the control")
    for arg in ("source", "metal-cpp", "profile", "work", "output"):
        parser.add_argument("--" + arg, type=lambda p: Path(p).resolve(), required=True)
    build(**vars(parser.parse_args()))

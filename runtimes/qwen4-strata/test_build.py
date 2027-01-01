"""CPU-only checks for private worker preparation."""

import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import build


class BuildTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name).resolve()
        self.profile = dict(
            exe=str(self.root / "shared" / "strata"),
            cwd="/control", host="localhost", port=3456, log="unused",
            arch="qwen4exp_q4_lite", backend="metal", model_name="fixture",
            vision=dict(exe="/reader", model="/model", mmproj="/proj", gpu=True),
            tokenizer="/tokenizer", qwen4_mtp="/draft", qwen4_mtp_mode="on",
            qwen4_mtp_spec=4, args=["--prefill", "4096"],
            env={"STRATA_METAL_F16": "1", "STRATA_KQP_METAL": "1"},
        )

    def test_vision_profile(self):
        self.profile["vision"] = dict(exe="/reader", model="/model", mmproj="/proj",
                                      gpu=True, max_tokens=1024, unrelated="omit")
        selected = build.worker_profile(self.profile, self.root / "worker")
        self.assertEqual(selected["vision"], dict(exe="/reader", model="/model",
                         mmproj="/proj", gpu=True, max_tokens=1024))

    def test_requires_gpu_vision(self):
        for vision in (None, dict(self.profile["vision"], gpu=False),
                       dict(self.profile["vision"], mmproj="relative")):
            with self.assertRaisesRegex(ValueError, "GPU vision"):
                build.worker_profile(dict(self.profile, vision=vision), self.root / "worker")

    def test_profile(self):
        worker = self.root / "other" / "strata"
        selected = build.worker_profile(self.profile, worker)
        self.assertEqual(selected["exe"], str(worker))
        self.assertNotEqual(selected["exe"], self.profile["exe"])
        self.assertTrue({"host", "port", "log"}.isdisjoint(selected))
        for field in ("env", "args", "qwen4_mtp", "tokenizer"):
            self.assertEqual(self.profile[field], selected[field])
        for bad in (dict(env={}), dict(backend="other"), dict(qwen4_mtp_spec=2)):
            with self.assertRaises(ValueError):
                build.worker_profile(dict(self.profile, **bad), worker)

    def test_prefill_opt_in(self):
        key = "STRATA_METAL_PP_LAYERS"
        worker = self.root / "other" / "strata"
        for layers in (1, 2, 40):
            result = build.worker_profile(self.profile, worker, layers)
            self.assertEqual(result["env"], {**self.profile["env"], key: str(layers)})
        self.assertNotIn(key, self.profile["env"])
        self.assertNotIn(key, build.worker_profile(self.profile, worker)["env"])
        for layers in (-1, 41):
            with self.assertRaises(ValueError):
                build.worker_profile(self.profile, worker, layers)
        for overrides in ({key: "2"}, {"STRATA_PROMPT_KPROF": "0"}, {"STRATA_METAL_PROMPT": "window"}):
            profile = dict(self.profile, env={**self.profile["env"], **overrides})
            with self.assertRaises(ValueError):
                build.worker_profile(profile, worker, 2)

    def test_q6_profile(self):
        base = dict(self.profile, model_name=build.Q6_XL)
        base["env"].update(STRATA_METAL_XS16="1", STRATA_METAL_XS_DIRECT="2",
                           STRATA_METAL_M2_RAGGED="4")
        result = build.worker_profile(base, self.root / "strata", 2)
        self.assertEqual(result["env"], {
            "STRATA_METAL_F16": "1", "STRATA_KQP_METAL": "1",
            "STRATA_METAL_XS_PREFILL": "2", "STRATA_METAL_M2_AOT": "1",
            "STRATA_PROMPT_GU_TG": "16,128,2", "STRATA_PROMPT_DN_TG": "16,128,2",
            "STRATA_METAL_PP_LAYERS": "2",
        })
        self.assertIn("STRATA_METAL_XS16", base["env"])
        self.assertNotIn("STRATA_PROMPT_GU_TG", base["env"])

    def test_q6_metal_libraries(self):
        staging = self.root / "aot"
        staging.mkdir()
        manifest = {}
        for name in ("prompt", "decode"):
            source = staging / (name + ".metal")
            source.write_text(name)
            key = build.digest(source)
            library = staging / (key + ".metallib")
            library.write_text("compiled " + name)
            manifest[name] = dict(msl=key, library=build.digest(library))
        (staging / "manifest.json").write_text(json.dumps(manifest))
        with patch("build.subprocess.run"):
            out = self.root / "out"
            (out / "metal").mkdir(parents=True)
            build.compile_metal("tool", self.root, out)
            self.assertEqual(len(list((out / "metal/m2").glob("*.metallib"))), 2)
            bad = self.root / "bad"
            (bad / "metal").mkdir(parents=True)
            (staging / "prompt.metal").write_text("stale")
            with self.assertRaisesRegex(ValueError, "prompt"):
                build.compile_metal("tool", self.root, bad)

    def test_no_overwrite_or_shared_build(self):
        p = self.root / "profiles" / "profile.json"
        p.parent.mkdir()
        p.write_text(json.dumps(self.profile))
        work = self.root / "work"
        previous = self.root / "previous"
        previous.mkdir()
        for out in (previous, self.root / "shared" / "tmp", work / "out", p.parent / "new"):
            with self.assertRaises((ValueError, FileExistsError)):
                build.build(self.root / "src", self.root / "include", p, work, out)
            self.assertFalse(work.exists())

    def test_worker_uses_verified_qsa_source(self):
        source, bundle, output = (self.root / n for n in ("source", "bundle", "output"))
        for root, data in ((source, b"corrected"), (bundle, b"stock")):
            (root / build.QSA).parent.mkdir(parents=True)
            (root / build.QSA).write_bytes(data)
        (bundle / "licenses").mkdir()
        self.profile["env"]["STRATA_METAL_KERNELS"] = str(bundle / "metal/kernels")
        worker = build.worker_profile(self.profile, output / "strata")
        self.assertNotIn("STRATA_METAL_KERNELS", worker["env"])
        self.assertIn("STRATA_METAL_KERNELS", self.profile["env"])
        with patch.dict(build.PINS, {build.QSA: build.digest(source / build.QSA)}):
            build.stage_resources(source, bundle, output)
            self.assertEqual((output / build.QSA).read_bytes(), b"corrected")
            self.assertEqual((bundle / build.QSA).read_bytes(), b"stock")
            (source / build.QSA).write_bytes(b"unexpected")
            with self.assertRaisesRegex(ValueError, "QSA"):
                build.stage_resources(source, bundle, self.root / "bad")

    def test_bundle(self):
        files = ("strata", "metal/m2/manifest.json", "metal/kernels/qsa.metal")
        manifest = self.root / "SHA256SUMS"
        for name in files:
            p = self.root / name
            p.parent.mkdir(exist_ok=True, parents=True)
            p.write_bytes(b"fixture")
        text = "".join(f"{build.digest(self.root / f)}  {f}\n" for f in files)
        manifest.write_text(text)
        self.assertEqual(build.verify_tree(self.root), build.digest(manifest))
        for bad in ("", text + text, text + "bad  ../outside\n"):
            manifest.write_text(bad)
            with self.assertRaises(ValueError):
                build.verify_tree(self.root)
        manifest.write_text(text)
        (self.root / "metal/kernels/qsa.metal").write_bytes(b"altered")
        with self.assertRaises(ValueError):
            build.verify_tree(self.root)


if __name__ == "__main__":
    unittest.main()

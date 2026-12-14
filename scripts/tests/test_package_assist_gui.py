import hashlib
from pathlib import Path
import runpy
import struct
import tempfile
import unittest
import zipfile


PACKAGE = runpy.run_path(str(Path(__file__).parents[1] / "package-assist-gui.py"))


def gui_pe():
    data = bytearray(256)
    data[:2] = b"MZ"
    struct.pack_into("<I", data, 0x3C, 64)
    data[64:68] = b"PE\0\0"
    struct.pack_into("<H", data, 88, 0x20B)
    struct.pack_into("<H", data, 88 + 0x44, 2)
    return bytes(data)


class PackageTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        self.output = root / "public"
        self.backend = root / PACKAGE["BACKEND"]
        self.backend.write_bytes(gui_pe())
        self.gui = root / "gui"
        self.gui.mkdir()
        for name in PACKAGE["REQUIRED"]:
            (self.gui / name).write_bytes(gui_pe() if name.endswith(".exe") else name.encode())
        (self.gui / "en-us").mkdir()
        (self.gui / "en-us" / "resources.pri").write_bytes(b"resources")

    def package(self):
        PACKAGE["package"](self.gui, self.backend, self.output)

    def test_public_boundary(self):
        self.package()
        archive = self.output / "windows-assist-gui.zip"
        sums = self.output / "SHA256SUMS"
        self.assertEqual(set(self.output.iterdir()), {archive, sums})
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        self.assertEqual(sums.read_bytes(), f"{digest}  {archive.name}\n".encode())
        with zipfile.ZipFile(archive) as reader:
            self.assertEqual(set(reader.namelist()),
                             PACKAGE["REQUIRED"] | {self.backend.name, "en-us/resources.pri"})
            self.assertEqual(reader.read(self.backend.name), self.backend.read_bytes())

    def test_rejects_runtime_and_incomplete_payload(self):
        for name in ("windows-capture-agent.exe", "SKILL.md", "windowsagent-release.json", "payload.zip"):
            with self.subTest(name=name):
                extra = self.gui / name
                extra.write_bytes(b"unexpected")
                self.assertRaises(ValueError, self.package)
                extra.unlink()
        (self.gui / "windows-assist-gui.pri").unlink()
        self.assertRaises(ValueError, self.package)
        self.assertFalse(self.output.exists())

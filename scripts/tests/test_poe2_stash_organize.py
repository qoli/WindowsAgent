import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

RULE = Path(__file__).resolve().parents[2] / "Rules/PathOfExileSteam.exe"
with patch.object(sys, "path", [str(RULE / "Tools"), str(RULE / "Skills/poe2-items/scripts"), *sys.path]):
    import stash_organize as sorting


class OrganizeTests(unittest.TestCase):
    def test_order_and_global(self):
        with tempfile.TemporaryDirectory() as folder:
            file = Path(folder) / "settings.json"
            profile = dict(enabled=False, autoNavigate=True, tabs=[[], ["Currency", "Gem"]], matches=[])
            request = json.dumps(dict(output=str(file), settings=profile))
            run = subprocess.run(["bash", str(RULE / "Tools/harness.sh"), "stash-organize", "collect"],
                                 input=request, capture_output=True, text=True)
            self.assertEqual(run.returncode, 0, run.stderr)
            args = dict(capture={}, pages=[dict(tab=2, layout="QUAD"), dict(tab=1, layout="NORMAL")],
                        settings=str(file), mode="PLAN", modifier="CTRL")
            result = sorting.prepare(args)
            self.assertFalse(result["enabled"])
            self.assertTrue(result["autoNavigate"])
            self.assertEqual([m["tab"] for m in result["routes"]], [2, 2])
            self.assertEqual([m["tab"] for m in result["pages"]], [2, 1])
            with self.assertRaises(sorting.StateError):
                sorting.prepare(dict(args, mode="APPLY"))
            with self.assertRaises(sorting.StateError):
                sorting.settings(dict(profile, tabs=[["Currency"], ["Currency"]]))

    def test_rectangles(self):
        item = dict(row=11, column=11, width=2, height=2)
        page = dict(source="process-memory", layout="NORMAL", result="COMPLETE", items=[item], occupied=4)
        self.assertEqual(sorting.history_mask(page).count("O"), 4)
        for changes in (dict(occupied=3), dict(items=[item, item]), dict(result="PARTIAL"),
                        dict(items=[dict(item, row=12)]), dict(unresolved=[1])):
            with self.assertRaises(sorting.StateError):
                sorting.history_mask(dict(page, **changes))

    def test_collect_patches(self):
        from PIL import Image
        import hashlib
        with tempfile.TemporaryDirectory() as folder:
            im = Image.new("RGB", (2560, 1440), (66, 65, 60))
            path = Path(folder) / "controls.png"
            capture = path.with_suffix(".json")
            q = {"global": str(capture), "tabCount": 2, "matches": [], "pages": [
                dict(capture=str(capture), x=110, y=120, grid="ALL", tab=1),
                dict(capture=str(capture), x=110, y=800, grid="Currency", tab=2)]}
            def store():
                im.save(path)
                capture.write_text(json.dumps(dict(image_path=str(path),
                    sha256=hashlib.sha256(path.read_bytes()).hexdigest(),
                    foreground=dict(executable_name=RULE.name, process_id=1),
                    rule=dict(id=RULE.name, generation="a"*64, status="matched", schemaVersion=7))))
            for x,y in [(1273,44),(110,800)]:
                im.paste((210,195,155), (x-3,y-3,x+3,y+3))
            im.paste((126,120,100), (107,117,113,123))
            store()
            profile = sorting.capture_settings(q)
            self.assertEqual(profile["tabs"], [[], ["Currency"]])
            self.assertTrue(profile["enabled"])
            self.assertFalse(profile["autoNavigate"])
            im.paste((60,60,60), (107,797,113,803))
            store()
            with self.assertRaises(sorting.StateError):
                sorting.capture_settings(q)

    def test_history_preserves_multiplicity_without_routing(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            settings = root / "settings.json"
            history = root / "history.json"
            settings.write_text(json.dumps(dict(enabled=True, autoNavigate=True, tabs=[[], []], matches=[])))
            items = [dict(row=1, column=i, width=1, height=1, metadataKey="Rings/Test") for i in (1, 2)]
            page = dict(index=1, source="process-memory", layout="NORMAL", result="COMPLETE",
                        occupied=2, items=items)
            history.write_text(json.dumps(dict(tabCount=2, tabs=[page, dict(page, index=2, result="PARTIAL")])))
            args = dict(capture={}, settings=str(settings), history=str(history), mode="PLAN",
                        modifier="CTRL", pages=[dict(tab=1, layout="NORMAL")])
            request = sorting.prepare(args)
            self.assertEqual(request["history"], [dict(tab=1, layout="NORMAL", mask="OO"+"E"*142,
                                                       keys=["Rings/Test", "Rings/Test"])])
            self.assertEqual(request["routes"], [])
            with self.assertRaises(sorting.StateError):
                sorting.prepare(dict(args, pages=[dict(tab=2, layout="NORMAL")]))

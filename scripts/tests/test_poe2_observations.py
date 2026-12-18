"""Check calibration shared across independently loaded PoE2 packages."""

import ast
import json
import unittest
from pathlib import Path


RULE = Path(__file__).resolve().parents[2] / "Rules/PathOfExileSteam.exe"
ACTIONS = RULE / "Actions"


def tree(name):
    path = ACTIONS / name / "main.star"
    return ast.parse(path.read_text(encoding="utf-8"), filename=str(path))


def constants(name):
    return {
        node.targets[0].id: ast.literal_eval(node.value)
        for node in tree(name).body
        if isinstance(node, ast.Assign) and isinstance(node.targets[0], ast.Name)
    }


class SharedObservations(unittest.TestCase):
    def test_keyboard_centres_match_inspected_strips(self):
        offsets = constants("inventory-grid")["CENTERS"]
        self.assertEqual(offsets, constants("bottom-row")["CENTERS"])
        x = [1692 + offset for offset in offsets]
        y = [823 + row * 70 for row in range(5)]
        for action, prefix in [
            ("inventory-scan", ""),
            ("stash-withdraw", "BAG_"),
            ("backpack-audit", "AUDIT_"),
            ("vendor-sale", "SALE_"),
            ("check-item", "BAG_"),
            ("return-item", ""),
            ("return-item-highlight", ""),
            ("withdraw-gems", ""),
            ("place-held-gem", ""),
            ("gem-placement", ""),
            ("return-gem", ""),
        ]:
            with self.subTest(action=action):
                values = constants(action)
                self.assertEqual(values[prefix + "X"], x)
                self.assertEqual(values[prefix + "Y"], y)
        self.assertEqual(constants("compact-bottom-row")["X"], x)
        for action in ("compact-bottom-row", "place-held-gem"):
            # The reference click point must round back to the native centre
            # within one pixel, including half-pixel ties.
            for axis, native in [("X", x), ("Y", y)]:
                if action == "compact-bottom-row" and axis == "Y":
                    continue
                points = constants(action)["CLICK_" + axis]
                self.assertEqual(len(points), len(native))
                for ref, physical in zip(points, native):
                    self.assertLessEqual(abs(ref * 4 - physical * 3), 2)

    def test_gem_headers_match_location_and_placement(self):
        classes = constants("locate-gems")["CLASSES"]
        for action in ("withdraw-gems", "place-held-gem", "return-gem"):
            self.assertEqual(constants(action)["CLASSES"], classes, action)

    def test_text_readers_pin_the_rule_models(self):
        profiles = json.loads((RULE / "rule.json").read_text())["runtimeProfiles"]
        expected = {
            "provider": "DirectML",
            "adapterIndex": 0,
            "detectionArtifactId": profiles["ocr/text-regions"]["artifactId"],
            "recognitionArtifactId": profiles["ocr/w480"]["artifactId"],
        }
        for action in ("locate-text", "open-stash", "gem-window", "vendor-sale", "map-waypoints"):
            checks = {}
            for node in ast.walk(tree(action)):
                if (isinstance(node, ast.Compare) and isinstance(node.ops[0], ast.NotEq)
                        and isinstance(node.left, ast.Subscript)
                        and isinstance(node.left.slice, ast.Constant)
                        and node.left.slice.value in expected
                        and isinstance(node.comparators[0], ast.Constant)):
                    checks[node.left.slice.value] = node.comparators[0].value
            self.assertEqual(checks, expected, action)

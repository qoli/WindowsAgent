"""Small offline fixtures. The private catalogue integrity check is optional."""

from collections import Counter
import json
import os
from pathlib import Path
import unittest

from bs4 import BeautifulSoup
from PIL import Image
import numpy as np

from campaign import community, topology, zones
from decoder import landmarks


class CampaignTest(unittest.TestCase):
    def test_refs_share_nodes_and_discard_markup(self):
        doc = BeautifulSoup(
            '<svg><line x1="1" y1="2" x2="3" y2="4"/>'
            '<line x1="3" y1="4" x2="5" y2="6"/>'
            '<text x="1" y="2">Boss</text>'
            '<text x="5" y="6">unknown</text></svg>',
            "html.parser",
        )
        self.assertEqual(
            topology(doc.svg),
            dict(
                source="db",
                points=[(1, 2), (3, 4), (5, 6)],
                edges=[(0, 1), (1, 2)],
                pins=[(0, "boss", "boss")],
            ),
        )

    def test_zone_is_scoped_to_exact_id_and_ignores_done_duplicates(self):
        def section(area):
            return f"""
            <button data-tabname="Room &lt;small&gt;{area}&lt;/small&gt;"></button>
            <div><div class="property">Area Level: 55</div>
            <div class="property"><a class="MonsterVarieties">Warden</a>
            <a class="WorldAreas" href="/us/Other">Other</a></div></div>
            <div class="card"><div><img alt="WorldMapContentChest">
              <div class="flex-grow-1 ms-2"><div>Chest {area}</div></div></div>
            <div><img alt="WorldMapContentChestDone">
              <div class="flex-grow-1 ms-2"><div>Old {area}</div></div></div>
            </div>"""

        doc = BeautifulSoup(section("G4_8a") + section("G4_8b"), "html.parser")
        result = dict(zones(doc, "Room", {"Warden": "守衛"}, {}))
        self.assertEqual(set(result), {"G4_8a", "G4_8b"})
        for key, z in result.items():
            self.assertEqual(z["act"], 4)
            self.assertEqual(z["level"], 55)
            self.assertEqual(
                [e["name"] for e in z["events"]], ["Warden", "Chest " + key, "Other"]
            )
            self.assertEqual(z["events"][0]["zh"], "守衛")
            self.assertEqual(z["events"][2]["to"], "Other")
            self.assertFalse(z["layouts"])

    def test_community_references_are_checked(self):
        data = dict(
            icons=[dict(id="myplayer", x=0.4, y=0.9), dict(id="boss", x=0.2, y=0.1)],
            lines=[dict(fromIconId=0, toIconId=1)],
        )
        output = community(data)
        self.assertEqual(output["points"], [[400, 900], [200, 100]])
        self.assertEqual(output["pins"][1][1], "boss")
        data["lines"][0]["toIconId"] = -1
        with self.assertRaises(ValueError):
            community(data)

    def test_symbol_coordinates_require_shape_and_color(self):
        # Numeric fixture with a repeated marker, not any game image.
        tile = np.random.default_rng(718).integers(10, 200, (30, 24), dtype=np.uint8)
        grid = np.zeros((90, 150, 3), np.uint8)
        for start in (10, 60, 110):
            grid[30:60, start : start + 24, 1] = tile
        grid[30:60, 10:34, 2] = 80
        grid[30:60, 60:84, 2] = 31
        grid[30:60, 110:134, 0] = 80
        self.assertEqual(
            list(landmarks(grid, [("boss", tile)])), [("boss", (22, 45), 19)]
        )
        self.assertEqual(
            list(landmarks(grid, [("beacon", tile)])), [("beacon", (122, 45), 19)]
        )

    @unittest.skipUnless(
        os.environ.get("ATLAS_INDEX"),
        "set ATLAS_INDEX for local public-data acceptance",
    )
    def test_public_catalog(self):
        path = Path(os.environ["ATLAS_INDEX"])
        d = json.loads(path.read_text())
        self.assertEqual(set(Counter(a["act"] for a in d.values())), set(range(1, 7)))
        self.assertEqual(d["G5_8_1"]["level"], 56)
        self.assertIn(
            "Caelus, Blighted Knight", [e["name"] for e in d["G5_8_1"]["events"]]
        )
        self.assertEqual(d["G5_4"]["zh"], "逸樂之窟")
        self.assertTrue(
            any(e["name"].startswith("Armando") for e in d["G5_4"]["events"])
        )
        self.assertTrue(
            any(layout.get("mode") == "clue" for layout in d["G1_2"]["layouts"])
        )
        self.assertTrue(
            any(
                p[2] == "Beira"
                for layout in d["G1_2"]["layouts"]
                for p in layout["pins"]
            )
        )
        self.assertIn([1, "event", "地標 1"], d["G2_3"]["layouts"][0]["pins"])
        for zone, name in (("G4_4_1", "寂靜大廳"), ("G4_4_2", "Yama The White")):
            diagram = d[zone]["layouts"][0]
            self.assertEqual(diagram["mode"], "sample")
            pins = {s: (i, k) for i, k, s in diagram["pins"]}
            self.assertEqual(pins[name][1], "event" if zone == "G4_4_1" else "boss")
            self.assertEqual(diagram["replacements"][str(pins[name][0])], 22)
            self.assertTrue(all("試煉 " + str(i) in pins for i in (1, 2, 3)))
        self.assertEqual(
            sum(
                layout.get("mode") in ("layout", "sample")
                for area in d.values()
                for layout in area["layouts"]
            ),
            182,
        )
        images = set()
        for k, area in d.items():
            self.assertTrue(k.startswith("G" + str(area["act"]) + "_"))
            self.assertTrue(area["name"])
            for layout in area["layouts"]:
                count = len(layout["points"])
                for idx, *_ in layout["pins"]:
                    self.assertTrue(0 <= idx < count)
                for edge in layout["edges"]:
                    self.assertTrue(all(0 <= idx < count for idx in edge))
                if layout.get("image"):
                    name = layout["image"]
                    self.assertNotIn(name, images)
                    images.add(name)
                    with Image.open(path.parent / "decoder" / name) as im:
                        self.assertEqual(list(im.size), layout["size"])
                        im.verify()
        self.assertEqual(len(images), 301)


if __name__ == "__main__":
    unittest.main()

import unittest

import replay


class ReplayTests(unittest.TestCase):
    def test_profiles_are_held_out_by_shape_and_value(self):
        _, development = replay.split_model(42)
        plan, validation = replay.split_model(42, True)
        for shape, values in validation.items():
            training = {v for _, rows in plan.PROTOTYPES[shape] for v in rows}
            self.assertTrue(values)
            self.assertTrue(set(values).isdisjoint(training | set(development[shape])))

    def test_geometry_is_independent_of_noise(self):
        plan, held = replay.split_model(42)
        grid, truth = replay.generate(held, 12, 1, 0, 3)
        noisy, other = replay.generate(held, 12, 1, 0.05, 3)
        self.assertEqual(truth, other)
        self.assertNotEqual(grid, noisy)
        self.assertNotIn(-1, grid)
        replay.baseline(plan, "NORMAL", grid)
        self.assertEqual(grid, replay.generate(held, 12, 1, 0, 3)[0])

    def test_lookahead_avoids_expensive_split(self):
        wide = (0, 2, 1)
        options = {0: [(1, 10, (0, 1, 1)), (3, 60, wide)], 1: [(2, 350, None)]}
        self.assertEqual(replay.solve(options, 1), {(0, 1, 1)})
        for choices in (options, replay.normalize(options)):
            self.assertEqual(replay.solve(choices, 64), {wide})

    def test_tie_retains_only_independent_rectangle(self):
        fixed = (2, 1, 1)
        options = {0: [(1, 10, (0, 1, 1)), (3, 20, (0, 2, 1))],
                   1: [(2, 10, (1, 1, 1))], 2: [(4, 10, fixed)]}
        self.assertEqual(replay.solve(replay.normalize(options), 64), {fixed})

    def test_empty_and_unknown_never_covered(self):
        plan, _ = replay.split_model(42)
        grid = [-1] * 144
        grid[1] = -2
        self.assertEqual(replay.solve(replay.candidates(plan, grid, 12), 64), set())
        self.assertFalse(replay.baseline(plan, "NORMAL", grid))

    def test_partial_and_special_pages_are_excluded(self):
        item = dict(row=1, column=1, width=1, height=1)
        probe = dict(item, width=0, height=0)
        tab = dict(layout="NORMAL", result="COMPLETE", unresolved=[], items=[item],
                   landingPlan=dict(points=[probe]))
        result = replay.audit({"stash": {"tabs": [tab, dict(tab, result="PARTIAL"), dict(layout="GEMS")]}})
        self.assertEqual([result[k] for k in ("pages", "abstentions", "missed", "partial", "special")],
                         [1, 1, 1, 1, 1])
        for invalid in ([item, item], [dict(item, column=12, width=2)]):
            with self.assertRaises(ValueError):
                replay.rectangles(invalid, 12)

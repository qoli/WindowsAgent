import unittest
from types import SimpleNamespace
from unittest.mock import Mock, patch

from PIL import Image

from tools.dexter import locator


def command(x=410, y=500, left=False, right=False, scroll=0):
    return SimpleNamespace(
        position=locator.ScreenPoint(x, y),
        left_down=left,
        right_down=right,
        scroll_ticks=scroll,
    )


class LocatorTest(unittest.TestCase):
    def setUp(self):
        self.image = Image.new("RGB", (1920, 1080))
        self.args = dict(
            roi=(160, 90, 1760, 990),
            cursor=(250, 200),
            targets={"A": "Click A", "B": "Click B"},
        )

    def test_invalid_requests_never_connect(self):
        with patch.object(locator, "open_once") as connect:
            for bad in [
                dict(targets={}),
                dict(targets={"A": " "}),
                dict(cursor=(0, 0)),
                dict(roi=(0, 0, 100, 100)),
                dict(roi=(-1, 0, 1919, 1080)),
            ]:
                with self.assertRaises(ValueError):
                    locator.locate_many(self.image, **(self.args | bad))
            connect.assert_not_called()

    def test_unsafe_predictions(self):
        down, up = command(left=True), command()
        for commands in [
            [],
            [down],
            [down, down, up],
            [down, command(right=True)],
            [down, command(scroll=1)],
            [down, command(x=600)],
            [command(x=-1, left=True), command(x=-1)],
        ]:
            with self.assertRaises(ValueError):
                locator._anchor("A", commands, self.args["roi"])

    def test_single_connection_and_no_partial_success(self):
        conn = Mock()
        conn.config.model = locator.MODEL
        conn.config.control_hz = 30
        conn.set_view.return_value = locator.VIEW

        def play(*args):
            desk = args[2]
            desk.apply(command(1365, 767, left=True))
            desk.apply(command(1365, 767))
            run = Mock()
            run.player.released = True
            run.outcome.error = None
            run.outcome.end.how = locator.PointerHow.RELEASED
            return run

        with (
            patch.object(locator, "open_once", return_value=conn) as connect,
            patch.object(locator, "Play", side_effect=play) as player,
        ):
            result = locator.locate_many(self.image, **self.args)
            self.assertEqual(
                result["anchors"],
                [{"item": name, "x": 1759, "y": 989} for name in ("A", "B")],
            )
            connect.assert_called_once()
            conn.warm_up.assert_called_once()
            conn.close.assert_called_once()
            self.assertEqual(player.call_count, 2)
            self.assertIsNot(
                player.call_args_list[0].args[2], player.call_args_list[1].args[2]
            )
            conn.settle_session_replies.side_effect = [None, TimeoutError()]
            with self.assertRaises(TimeoutError):
                locator.locate_many(self.image, **self.args)
            self.assertEqual(conn.close.call_count, 2)


if __name__ == "__main__":
    unittest.main()

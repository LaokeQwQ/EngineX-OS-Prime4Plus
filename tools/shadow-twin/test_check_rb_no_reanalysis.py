"""Exercise the other-deck load without starting Engine."""

import unittest
from unittest.mock import Mock, patch

try:
    import numpy  # noqa: F401  the bench's sticks are made with it
except ImportError:
    raise unittest.SkipTest("needs numpy")
import check_rb_no_reanalysis as bench


class OtherDeckTest(unittest.TestCase):
    def test_core_reloads_the_first_track_on_a_second_local_deck(self):
        players = {"JP07", "JP08", "JP13", "JP14"}
        two = {"JC16", "JP11", "JP11S", "JP20", "NH08", "NH08S", "NH10"}
        four = {"JC11", "JC11S", "JP21", "JP24", "RMZ2"}
        self.assertEqual(set(bench.twin.BOARDS), players | two | four)
        for board in sorted(bench.twin.BOARDS):
            with self.subTest(board=board), patch.multiple(bench.twin, BOARD=board, PLAYER=board in players):
                driver = Mock()
                cells = bench.Cells(driver, 60)
                tracks = bench.matrix_specs(60)
                cells.specs["RBCORE"] = tracks
                cells.core()
                driver.load.assert_called_with("other-deck", tracks[0], deck=2 if board in two else 3)

"""Numerical checks for the reference used to assess converter headroom."""
import unittest
import numpy as np
from measure import true_peak_reference


class ReferenceTest(unittest.TestCase):
    def test_nyquist_is_not_doubled(self):
        for over in (1, 2, 16):
            self.assertAlmostEqual(true_peak_reference((-1.) ** np.arange(4096), over), 0.)

    def test_odd_length_last_bin_is_not_nyquist(self):
        x = np.cos(2 * np.pi * 50 * np.arange(101) / 101)
        self.assertAlmostEqual(true_peak_reference(x), 0., places=4)

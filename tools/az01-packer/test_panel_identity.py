"""panel_identity.py: the answers a panel stand-in gives, against the ones Engine 5.4.0 has accepted in the sandbox."""
import importlib.util
from pathlib import Path
import unittest

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("panel_identity", HERE / "panel_identity.py")
panel_identity = importlib.util.module_from_spec(spec)
spec.loader.exec_module(panel_identity)

DEVICE = """
	<Device type="USB" realName="Controller">
		<class name="MIDI">
			<property name="DeviceInquiryResponse" value="%s"/>
			<property name="AssignmentFileName" value="%s"/>
		</class>
	</Device>
"""
KNOWN = "".join(DEVICE % row for row in (
    ("7E ?? 06 02 00 02 0B 08 ?? ?? ?? ?? ?? ?? 20", "JC11 Mixer"),
    ("7E ?? 06 02 00 02 0B 08 ?? ?? ?? ?? ?? ?? 00", "JC11 Controller"),
    ("7E ?? 06 02 00 02 0B 12", "JP21 Controller"),
    ("7E ?? 06 02 00 01 3f 3f ?? ?? ?? ?? ?? ?? 00", "NH08 Controller"),
))


class PanelIdentityTest(unittest.TestCase):
    def test_answers_engine_accepted(self):
        for board, version, kind, want in (
                ("JC11", "01.48", "dfu", "F0 7E 00 06 02 00 02 0B 08 00 00 00 01 04 08 00 F7"),
                ("JP21", "1.3.0.2", "rbin", "F0 7E 00 06 02 00 02 0B 12 00 00 01 03 00 02 00 F7"),
                ("NH08", "1.0.0.49", "rbin", "F0 7E 00 06 02 00 01 3F 3F 00 00 01 00 00 31 00 F7")):
            self.assertEqual(panel_identity.identity(KNOWN, board, {"version": version, "type": kind}), want, board)

    def test_the_displays_in_the_jog_wheels(self):
        known = "".join(DEVICE % ("7E ?? 06 02 00 02 0B %s" % reply, board + " Display") for reply, board in (
            ("08 ?? ?? ?? ?? ?? ?? 10", "JC11"), ("08 ?? ?? ?? ?? ?? ?? 30", "JC11"), ("06", "JP07")))
        for number, pid in (("10", "9008"), ("30", "b008")):  # as the PRIME 4's entries have it
            known = known.replace('?? %s"/>\n\t\t\t<property name="AssignmentFileName" value="JC11 Display"/>' % number,
                                  '?? %s"/>\n\t\t\t<property name="AssignmentFileName" value="JC11 Display"/>\n\t\t\t<property name="UpdateOrder" value="3" />\n\t\t\t<property name="Pid" value="%s" />' % (number, pid))
        self.assertEqual(panel_identity.displays(known, "JC11", {"version": "00.27", "type": "dfu"}), [
            ("PRIME 4 Left Wheel Display", "PRIME 4 Left Wheel Display MIDI 1", "F0 7E 00 06 02 00 02 0B 08 00 00 00 00 02 07 10 F7", "9008"),
            ("PRIME 4 Right Wheel Display", "PRIME 4 Right Wheel Display MIDI 1", "F0 7E 00 06 02 00 02 0B 08 00 00 00 00 02 07 30 F7", "b008")])
        self.assertEqual(panel_identity.displays(known, "JP07", {"version": "00.21", "type": "dfu"}), [
            ("JP07 Wheel Display", "JP07 Wheel Display MIDI 1", "F0 7E 00 06 02 00 02 0B 06 00 00 00 00 02 01 01 F7", "")])
        self.assertEqual(panel_identity.displays(known, "NH08", {"version": "1.0.0.49", "type": "rbin"}), [])

    def test_no_guess_for_what_it_does_not_know(self):
        with self.assertRaises(ValueError):
            panel_identity.identity(KNOWN, "JC16", {"version": "00.79", "type": "dfu"})
        with self.assertRaises(ValueError):
            panel_identity.identity(KNOWN, "JP21", {"version": "1.3.0", "type": "rbin"})


if __name__ == "__main__":
    unittest.main()

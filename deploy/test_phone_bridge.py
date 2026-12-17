"""Команды телефонного моста без Bluetooth, D-Bus и настоящего набора."""
import importlib.util
import unittest
from pathlib import Path
from unittest.mock import Mock


source = Path(__file__).resolve().parents[1] / 'server/tools/phone_bridge.py'
spec = importlib.util.spec_from_file_location('phone_bridge', source)
bridge = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bridge)


class PhoneBridgeTest(unittest.TestCase):
    def setUp(self):
        self.phone = Mock(spec=['state', 'invoke'])
        self.phone.state.return_value = ('/gateway', [('/call/1', 'incoming', '123')])
        self.bridge = bridge.Bridge(self.phone, 'capture', 'playback')

    def test_expired_id_cannot_answer_a_new_call_on_same_path(self):
        old_id = self.bridge.status()['calls'][0]['id']
        self.phone.state.return_value = ('/gateway', [])
        self.assertEqual(self.bridge.status()['calls'], [])
        self.phone.state.return_value = ('/gateway', [('/call/1', 'incoming', '123')])
        self.assertNotEqual(self.bridge.status()['calls'][0]['id'], old_id)
        with self.assertRaises(bridge.Unavailable):
            self.bridge.command('answer', old_id, '')
        self.phone.invoke.assert_not_called()

    def test_answer_rechecks_call_state(self):
        call_id = self.bridge.status()['calls'][0]['id']
        self.bridge.command('answer', call_id, '')
        self.phone.state.return_value = ('/gateway', [('/call/1', 'active', '123')])
        with self.assertRaises(bridge.Unavailable):
            self.bridge.command('answer', call_id, '')
        self.phone.invoke.assert_called_once_with('/call/1', bridge.CALL, 'Answer')

    def test_dial_rejects_busy_phone(self):
        self.phone.state.return_value = ('/gateway', [('/call/1', 'active', '123')])
        with self.assertRaises(bridge.Unavailable):
            self.bridge.command('dial', '', '+12025550123')
        self.phone.invoke.assert_not_called()

    def test_dial_rejects_invalid_number(self):
        self.phone.state.return_value = ('/gateway', [])
        with self.assertRaises(bridge.Unavailable):
            self.bridge.command('dial', '', 'abc')
        self.phone.invoke.assert_not_called()

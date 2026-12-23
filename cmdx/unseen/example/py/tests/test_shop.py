import json
import unittest
from unittest import mock

import requests
from shop import total


def verify(value):
    assert value == 3


def test_seen():
    verify(total([1, 2]))


def test_outside():
    got = json.loads("[1, 2]")
    assert total(got) == 3


def test_outside_callback():
    requests.get("http://a", hooks=lambda r: total(r))


def test_undeclared():
    check_total(total([1, 2]))


def test_method(client):
    client.get("/a").check()


def test_called(check):
    check(total([1, 2]))


class TestShop(unittest.TestCase):
    def test_self(self):
        requests.verify(self, total([1]))

    def test_mock(self):
        m = mock.Mock()
        requests.send(m)
        m.close.assert_called_once()

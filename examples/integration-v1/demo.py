"""Run the v1 client against a disposable QuietDesk server containing fictional accounts."""

import argparse
from getpass import getpass
import os
from urllib.parse import urlsplit

from quietdesk_v1 import Client


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("origin")
    parser.add_argument("organization")
    parser.add_argument("device")
    commands = parser.add_subparsers(dest="action", required=True)
    commands.add_parser("device")
    commands.add_parser("submit").add_argument("idempotency_key")
    for action in ("status", "revoke"):
        commands.add_parser(action).add_argument("request_id")
    args = parser.parse_args()
    if urlsplit(args.origin).hostname not in ("127.0.0.1", "::1"):
        parser.error("Use a disposable loopback server for this example")
    token = os.environ.get("QUIETDESK_DEMO_TOKEN") or getpass("Temporary integration token: ")
    client = Client(args.origin, args.organization, args.device, token)
    if args.action == "device":
        print(client.device())
    elif args.action == "submit":
        print(client.create_assistance("connectivity", args.idempotency_key))
    elif args.action == "status":
        print(client.assistance(args.request_id))
    else:
        print(client.revoke_assistance(args.request_id))


if __name__ == "__main__":
    main()

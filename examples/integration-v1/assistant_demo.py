"""Explain a selected fictional observation and update a mock ticket after confirmation."""

import argparse


FIXTURES = {
    "recent-heartbeat": (
        "A recent service heartbeat shows the fictional device was online. "
        "Ask the custodian whether the problem persists.",
        "A recent heartbeat was observed. Follow-up with the custodian was suggested.",
    ),
    "stale-heartbeat": (
        "The fictional device has no recent service heartbeat. "
        "Ask the custodian to check whether QuietDesk is running.",
        "No recent heartbeat was observed. A local check by the custodian was suggested.",
    ),
}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--allow-fixture", required=True, choices=FIXTURES,
                        help="Select the single fictional fact the assistant may use")
    args = parser.parse_args()
    suggestion, summary = FIXTURES[args.allow_fixture]
    print("Suggestion:", suggestion)
    print("Proposed summary:", summary)
    ticket = {"id": "DEMO-101", "summary": None}
    try:
        confirmed = input(f"Write the summary to fictional ticket {ticket['id']}? [y/N] ").strip().lower() == "y"
    except EOFError:
        confirmed = False
    if confirmed:
        ticket["summary"] = summary
        print(f"Mock ticket {ticket['id']} updated:", ticket["summary"])
    else:
        print(f"Mock ticket {ticket['id']} still has no summary.")


if __name__ == "__main__":
    main()

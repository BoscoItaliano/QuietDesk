"""Explain a selected fictional diagnostic locally and confirm any summary by hand."""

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
    try:
        confirmed = input("Print the summary for manual copy? [y/N] ").strip().lower() == "y"
    except EOFError:
        confirmed = False
    if confirmed:
        print("Confirmed summary:", summary)
    else:
        print("Summary declined.")


if __name__ == "__main__":
    main()

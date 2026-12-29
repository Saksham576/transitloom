# Transitloom community roadmap

Which route do you wish you could look up? Start with [a conversation](https://github.com/austeralabs/transitloom/discussions/21) or pick an [open task](https://github.com/austeralabs/transitloom/issues?q=is%3Aopen+is%3Aissue+label%3A%22good+first+issue%22). You can contribute in English or Turkish.

## Open for contributions

| Goal | First step | How to tell it helped |
| --- | --- | --- |
| Find public timetables | Check [a ferry timetable](https://github.com/austeralabs/transitloom/issues/18), [Ankara buses](https://github.com/austeralabs/transitloom/issues/19) or [Bursa rail](https://github.com/austeralabs/transitloom/issues/20). | A second person can follow a dated public link and tell which services it covers. Gaps are explicit. |
| Help a first-time operator | Explain [transit terms](https://github.com/austeralabs/transitloom/issues/9), [demo access](https://github.com/austeralabs/transitloom/issues/10) or [live data sources](https://github.com/austeralabs/transitloom/issues/11). | A reader can find a timetable, sign in locally or distinguish a private fleet from a passenger feed. |
| Make the interface clearer | Review the Turkish [coverage labels](https://github.com/austeralabs/transitloom/issues/12) or [search messages](https://github.com/austeralabs/transitloom/issues/13). Improve [report dates](https://github.com/austeralabs/transitloom/issues/14) or [country totals](https://github.com/austeralabs/transitloom/issues/15). | People can understand the results in both languages, including with assistive technology. |
| Protect timetable checks | Add tests for [unread tables](https://github.com/austeralabs/transitloom/issues/16) or [leap days](https://github.com/austeralabs/transitloom/issues/17). | A small local test catches a regression without a running city. |

## Under discussion

- **Adopt a City.** Could a volunteer revisit a public timetable when the schedule changes? Share a single check in [City Data](https://github.com/austeralabs/transitloom/discussions/categories/city-data) first. Include what you verified and what remains unknown. A second observation can show whether the source changed.
- **Separate live sources.** Some agencies have different addresses for alerts, trip updates and vehicle positions. Add a public example or discuss behavior in [issue #5](https://github.com/austeralabs/transitloom/issues/5) before implementing changes.

## How to influence the next change

Start in [Ideas](https://github.com/austeralabs/transitloom/discussions/categories/ideas) with one concrete problem, who encounters it and how to check a fix. Link a public example if possible. If the idea already exists, add evidence or a use case to the thread.

Maintainers weigh impact on riders and operators, reproducibility, contributor interest and ongoing maintenance. For a larger change, agree on scope in a public issue before coding. Link the decision and follow-up pull request there so the original reporter can check the result. These are priorities for discussion, with no promised release dates.

The [AGPL core commitment](README.md#open-core-and-our-promise) applies throughout. Contributions are welcome in the core. See [Enterprise boundaries](CONTRIBUTING.md#core-and-enterprise) before choosing files to change.

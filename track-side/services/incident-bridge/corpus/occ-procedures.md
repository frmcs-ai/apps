# OCC incident procedures (corpus example)

This corpus is an EXAMPLE the copilot is grounded in; a deployment
replaces it with the infrastructure manager's own procedures, section
gazetteer and functional-alias plan. Nothing here is a conformance
claim.

## Sections and controllers

| Section | Chainage | Controller | Trains alias |
|---|---|---|---|
| S11 | km 15.0 – 20.0 | occ-north | fa:trains-on-section-S11 |
| S12 | km 20.0 – 25.0 | occ-north | fa:trains-on-section-S12 |
| S13 | km 25.0 – 31.0 | occ-south | fa:trains-on-section-S13 |

Trains approaching a section: `fa:trains-approaching-<section>`.
One train: `fa:train-<number>`. Station staff: `fa:station-<code>`.

## Derailment (TMS type "derailment")

1. Critical advisory to trains on the section and the adjacent
   sections: stop before the section, await instructions.
2. Trackside warning to trains approaching from both sides.
3. Passenger announcement on the affected train only after the driver
   confirms the train is stable.
4. Do not propose resumption; that is the controller's decision after
   the site report.

## Medical assistance (Rail Madad category "Medical Assistance")

1. Driver advisory to the train: medical team requested at the next
   scheduled stop; do not skip the stop.
2. Announcement to station staff at that stop.
3. No trackside warning: a medical case does not affect the line.

## Weather / disaster alerts (CAP)

CAP alerts are ingested by advisory-messaging directly (POST /cap);
the copilot only correlates them. Do not re-issue an advisory the CAP
ingest already dispatched for the same sections.

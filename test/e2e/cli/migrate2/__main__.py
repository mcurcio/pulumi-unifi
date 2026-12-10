"""The second migration proof program (test/e2e/README.md step 9).

Two stacks, chosen by `part`, for the renamed properties the migrate stack
cannot hold:

  appblock  an app block with applicationCategoryIds and every schedule
            bound (appCategoryIds, dateStart/dateEnd, timeRangeStart/
            timeRangeEnd before the rename). Its own stack: the pre-change
            provider's create of an app block replaced the whole collection
            (measured: a post of one app block deletes every other one), so
            it cannot share a controller with the migrate stack's app block.
            It moves like the migrate stack: up with no change, then refresh.
  days      a QoS rule with date bounds, created by the one provider only
            (no migration): a QoS rule takes startDate/stopDate only in
            CUSTOM mode, which requires repeatOnDays, and the controller
            answers the days in lower case (measured: MON in, mon back),
            which the provider reads as declared. A pre-change state of such
            a rule cannot move (test/e2e/README.md step 9).

  prefix  unique name prefix for this run (every object carries it)
  part    appblock or days
"""

import pulumi

try:
    import pulumi_unifi_native as unifi
except ImportError:  # the pre-change SDK, under the package's former name
    import pulumi_unifi as unifi

cfg = pulumi.Config()
prefix, part = cfg.require("prefix"), cfg.require("part")
legacy = hasattr(unifi, "sites")  # the SDK built before the one public surface

if part == "appblock":
    if legacy:
        obj = unifi.network.FirewallAppBlock(
            "fab2", name=f"{prefix}-mig-fab2", target_type="APP_CATEGORY", app_category_ids=[3],
            schedule={"mode": "CUSTOM", "dateStart": "2027-03-01", "dateEnd": "2027-03-31", "timeAllDay": False,
                      "timeRangeStart": "08:00", "timeRangeEnd": "17:00"})
    else:
        obj = unifi.firewall.AppBlock(
            "fab2", name=f"{prefix}-mig-fab2", target_type="APP_CATEGORY", application_category_ids=[3],
            schedule={"mode": "CUSTOM", "startDate": "2027-03-01", "stopDate": "2027-03-31", "allDay": False,
                      "startTime": "08:00", "stopTime": "17:00"})
else:
    obj = unifi.qos.Rule(
        "qos5", name=f"{prefix}-mig-qos5", objective="LIMIT", download_limit_kbps=1000,
        schedule={"mode": "CUSTOM", "repeatOnDays": ["MON"], "startDate": "2027-03-01", "stopDate": "2027-03-31",
                  "allDay": True},
        source={"matchingTarget": "ANY"}, destination={"matchingTarget": "ANY"})

pulumi.export("ids", {("fab2" if part == "appblock" else "qos5"): obj.id})

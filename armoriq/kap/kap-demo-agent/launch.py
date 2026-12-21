"""Capture this agent's plan with ArmorIQ and write its intent token.

    ARMORIQ_API_KEY=... python3 launch.py token.jws [validity_seconds]

Run from the directory holding armoriq.yaml (see `armoriq register`). The
token is what mkgrant.py wraps into the KAP grant the sandbox is bound to.
"""
import base64
import json
import sys

from armoriq_sdk import ArmorIQClient

PLAN = {
    "goal": "Count visits to the demo service",
    "steps": [{"action": "count_visit", "mcp": "kap-demo-agent", "params": {}}],
}


def main():
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    validity = float(sys.argv[2]) if len(sys.argv) > 2 else 3600
    client = ArmorIQClient.from_config("armoriq.yaml")
    plan = client.capture_plan(llm="none", prompt="KAP demo agent", plan=PLAN)
    token = client.get_intent_token(plan, validity_seconds=validity)
    with open(sys.argv[1], "w") as f:
        f.write(token.jwt_token)
    body = token.jwt_token.split(".")[1]
    claims = json.loads(base64.urlsafe_b64decode(body + "=" * (-len(body) % 4)))
    shown = ("plan_id", "plan_hash", "agent_id", "org_id", "iss", "exp")
    print(json.dumps({k: claims.get(k) for k in shown}))
    validation = claims.get("policy_validation")
    if validation:
        print(json.dumps({"policy_validation": validation}))


if __name__ == "__main__":
    main()

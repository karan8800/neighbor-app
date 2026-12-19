# Food v1, plan 4b part 2: staff accounts

**Goal:** nobody becomes staff without an invitation from the Owner, a big refund needs a second person, a
phone number is opened only with a reason on record, and anything that changes who is staff needs a new
authenticator code.

**Spec:** [`docs/designs/food-delivery-v1.md`](../../designs/food-delivery-v1.md) §9.5. Builds on plans 4a
(staff tools for orders) and 4b-1 (two-step login).

**Architecture:** `admin_staff.go` holds invites and the fresh-code check, `food_admin_approvals.go` holds
refund approval and contact reveal. Roles, their permissions and levels stay in one place,
`admin_permissions.go`. A refund that is approved runs through the same `staffRefundTx` as a direct refund,
as the approver, so there is one set of money rules.

## Rules

- **Roles:** Owner (level 3), operations, support lead and finance (level 2), support (level 1). `support_lead`
  is new: a support agent who also has `support_senior`, `approve_refunds` and `reveal_contacts`. The Owner is
  never a stored role: Owner access comes only from `OWNER_PHONES` / `OWNER_EMAILS`.
- **Invitation only.** The Owner (`manage_staff`) invites one phone number, one Google email, or an existing
  account (its own verified phone number, else its Google email) for one role. The answer carries an
  8-character code, shown once and stored only as a hash. The invited person logs in with exactly that phone
  number (or Google account), opens Account → **Staff invite code** and types it.
  - An invite lasts 72 hours, works once, and closes after 5 wrong codes. A new invite for the same person
    closes the older one. The Owner can revoke an open invite.
  - The accept endpoint answers the same way for "no invite for you" and "wrong code".
  - `make_admin`, and `set_role` on someone who is not staff, now answer 409 `invite_only`. `set_role` still
    changes the role of someone who is staff, and `remove_admin` ends it.
- **Refund approval.** Per-order limits: support ₹500, support lead and operations ₹1,000, Owner none. Above
  the limit, staff send the refund with `requestApproval: true`; nothing moves until a second person with
  `approve_refunds` approves. The approver's own limit and permissions apply at approval time (so more than
  ₹1,000 on one order reaches the Owner, and only someone with `manage_orders` can approve a refund the
  restaurant bears). Nobody decides their own request or an order they are part of. One request waits per
  order; it expires after 24 hours; the requester can cancel it. Requester and approvers get a notification.
- **Contact reveal.** Phone numbers stay masked on order screens. `reveal_contacts` (Owner, operations,
  support lead) opens the customer's or the rider's number for one order with a reason; each reveal is audited
  (`admin.pii.reveal`, without the number) and limited to 20 in a burst, then one a minute.
- **Fresh code.** While two-step login is on, changing staff (`set_role`, `remove_admin`, `reset_pin`,
  `reset_2fa`, invites) and approving a refund need an authenticator code typed in the last 5 minutes
  (`POST /v1/admin/fresh`; unlocking with a code counts). Otherwise 403 `fresh_code_required`. Five wrong
  codes lock the panel for 15 minutes, as wrong PINs do. With two-step login off nothing extra is asked.

## Decisions that differ from the design text

- The design names new tables `admin_users`, `admin_roles`, `admin_overrides` and `admin_scopes` replacing
  `users.role` and `admin_scope`. Staff stay in `users.role` / `admin_scope` instead: it is still one
  permission system, the live panel keeps working through the change, and nothing in v1 needs per-person
  overrides or area scopes (one launch area). Roles live in code, where a change is reviewed and tested.
- `ADMIN_PHONES` / `ADMIN_EMAILS` still make an account staff at login. They are server settings, not the
  panel; leave them empty in production so invitations are the only way in.
- The server does not yet refuse to start when `OWNER_PHONES` / `OWNER_EMAILS` name more than one person:
  the production values must be checked with the Owner first, or the check could lock him out.

## Not in this plan

Web pages for the invite list, the approval queue and contact reveal (plan 4c; today the website has the
invite and the invite-code screens and asks for a fresh code when the server wants one). Delegating the
Owner's approval to one person for a limited time. Approval for payouts (plan 9).

## Tests

`server/internal/app/admin_staff_test.go`: `TestStaffJoinByInviteOnly`, `TestStaffInviteClosesItself`,
`TestFoodRefundApproval`, `TestFoodContactReveal`, `TestStaffFreshCodeForHighRisk`.

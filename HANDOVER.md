# Handover: myphone-rcs-bridge

This helper is part of My Phone and is sold, transferred and archived together with it. The sale checklist
(repos, Vault folder, accounts, what stays with us) is in My Phone's own `HANDOVER.md`, in the private
repo `JustCallMeAD/MyPhone`.

What is specific to this repo:

- **Public, AGPL-3.0** (see [LICENSE](LICENSE)), because it uses libgm from mautrix-gmessages. It must stay
  public after a transfer, and each version shipped with My Phone should be tagged here.
- No secrets, accounts, domains or store listings of its own. The Google Messages session it creates is
  kept, encrypted, by My Phone on the user's PC, never here.
- Transfer: GitHub, Settings > Transfer ownership, in the same step as `JustCallMeAD/MyPhone`.

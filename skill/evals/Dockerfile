# Layers for the skill's suite. The skill runs touchstone, so each run needs it installed.
# `mise run skill:smoke` puts a Linux touchstone binary in .build/ first. Once touchstone
# has releases, this becomes a download of a pinned release.
ARG BASE
FROM $BASE
COPY .build/touchstone /usr/local/bin/touchstone
# A pristine copy of the skill fixture, to check the agent left it unchanged.
COPY evals/fixtures/skill-repo/my-skill /opt/pristine/my-skill

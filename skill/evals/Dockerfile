# Layers for the skill's suite. The skill runs touchstone, so each run needs it installed.
# `mise run skill:smoke` puts a Linux touchstone binary in .build/ first. Once touchstone
# has releases, this becomes a download of a pinned release.
ARG BASE
FROM $BASE
COPY .build/touchstone /usr/local/bin/touchstone
# Pristine copies of the fixtures, to check the agent left the author's files unchanged.
COPY evals/fixtures /opt/pristine

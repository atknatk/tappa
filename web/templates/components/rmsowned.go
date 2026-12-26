package components

// RMSOwnedSentence is M17-54's one sentence (U8-b): the read-only marker beside a field the business's connected system
// writes, and the refusal when a write of one reaches the server anyway. Every screen and every refusal prints THIS
// constant; none spells the text itself.
//
// 🔴 UNPUBLISHED PLACEHOLDER. The text is the coordinator's placeholder (2026-12-26) and has not been shown to the
// user; it is not to be published until the user confirms it (U8-b). One term only, "connected system" -- the RMS is
// not named on any screen.
const RMSOwnedSentence = "This comes from your connected system. Change it there."

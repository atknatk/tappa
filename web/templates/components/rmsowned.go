package components

// RMSOwnedSentence is M17-54's one sentence (U8-b): the read-only marker beside a field the business's connected system
// writes, and the refusal when a write of one reaches the server anyway. Every screen and every refusal prints THIS
// constant; none spells the text itself.
//
// USER-approved 2026-12-26 (text page). The user approved the text page with this sentence on it, word for word (U8-b);
// the text is frozen -- a change goes back to the user first. One term only, "connected system" -- the RMS is not named
// on any screen.
const RMSOwnedSentence = "This comes from your connected system. Change it there."

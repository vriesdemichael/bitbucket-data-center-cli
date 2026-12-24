---
search:
  boost: 0.3
---

# ADR-106: A view does less where its client does less, and each loss has a fallback

bb's views work in every client that renders MCP Apps, however little it passes on, and nothing depends on a view: every tool answers in full, and a view only shows it (ADR-101). A client is not placed on a ladder. Each thing a view asks of its host is given or not on its own, so each has a fallback of its own, and a view that loses one keeps the rest.

| What a view asks of its host | What the person gets from it | Without it |
|---|---|---|
| **Drawing**, from the data in the result's `_meta` | The view, drawn from show's answer | The view reads its data with a call of its own; where that is refused or loses it, it says it cannot be drawn, and the model answers in words |
| **Updates and actions**, calls to bb's tools | A view stays current, opens a pull request's other views and lists in place, and acts through the model's own tools; a form suggests branches and reviewers and is submitted | The view says when it was read and that it does not update, what the server offers opens Bitbucket, and a form hands what the person wrote to the conversation |
| **Links**, opened by the host | A link opens in the person's browser | The view shows the address, with Copy |
| **Full screen**, as a display mode | Expand opens over the whole window, where a diff is Bitbucket's diff page, one file at a time | Expand opens the view in place |
| **Ask in chat**, a message | Ask about this sends the lines picked in a diff, or a form's draft, to the conversation | No Ask about this; a form hands its draft over through the view's context, or as text to select |
| **Word to the model**, an update of its context | Add to chat context, and the model is told what the person opened or what changed | No Add to chat context; the model learns it from Bitbucket |
| **Theme and fonts** | The view looks like the app around it | Colours of its own for light and dark, and the system's font |
| **A frame that follows its height** | The whole view, without scrolling | The view scrolls inside the frame |

Five rules hold for every row.

- **A host is taken at its word where it says no.** A capability it leaves out is never tried: the view draws the fallback from the start, with no button that cannot work. A host that lists its display modes without fullscreen is not asked for it; one that lists none is asked.
- **A host that says yes and then refuses gets the fallback when it refuses.** Where the person pressed for the thing itself, the view says in one sentence that this client did not do it, and offers the way through Bitbucket or the address to copy. A refused fullscreen stands for the view's life, and fullscreen the host opened is the host's to close.
- **Where a host's yes is known to hide a refusal, the fallback comes with the yes.** A host can answer that it opened an http address and open nothing, so after a press on an http link the view shows the address to copy, whatever the host answered, and says that it may not have opened. A host's yes to an https address stands, since every host measured opens one.
- **A fallback changes nothing and asks nothing.** It never writes to Bitbucket and never tries again on its own what was refused.
- **A fallback does not go by the client's name.** It follows what the host declares and answers.

A view promises only what is known: that a host took a context, not that the model read it. A new thing a view asks of its host comes with its fallback, a row here, a browser test of the view without it, and, where a person would notice it gone, a tile in the client check (ADR-107). `TestEveryTileOfTheClientCheckHasARecordedFallback` holds the tiles to this table.

Which client gives what is kept in no record, since it changes with each client's release. The client check measures it in the client at hand, and the AI and LLMs page says it for people.

The people who use bb do not choose their client for its MCP Apps support, and clients do not do less along one line: what one drops, another passes on. A view that showed nothing wherever one thing was missing would show nothing in most of them.

## Not chosen

- **Requiring a client that passes everything on**: A person's client is rarely theirs to choose.
- **Named tiers, such as basic and full**: Clients do not fall on a ladder, so a tier would misstate them.
- **Deciding by the client's name and version**: A name says nothing of the next release, and a client bb has never seen would get no view at all.
- **Hiding a view where something is missing**: What the view still shows, laid out as Bitbucket lays it out, is most of why it is there.
- **Trying what the host said it does not do**: A button that fails on every press teaches the person not to press.

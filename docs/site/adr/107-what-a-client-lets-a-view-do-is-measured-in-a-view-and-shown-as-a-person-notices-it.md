---
search:
  boost: 0.3
---

# ADR-107: What a client lets a view do is measured in a view, and shown as a person notices it

What a client lets a view do is measured, not read from what it declares. Nearly all of it passes between the page and its host, where the server sees nothing, and a declaration does not say whether the thing works. check_views, which the model calls when the person asks what their client can do with views or why a view lacks something, shows a check that tries each thing from inside a view. diagnose runs in the server, cannot measure it, and draws no view, so a question about the setup runs no check.

The check is a tool and a page of its own, ui://bb/check, since a host binds a page to a tool and the check's network tries need a page that declares domains. Alone among bb's pages it declares Bitbucket's address, to set what the host says it approved against what gets through, and asks for clipboard writes, to copy its report. It sends no credential there, reads nothing from there into its report, and draws no Bitbucket data. It goes with show.

- **What it tries on its own changes nothing.** It reads its own fixtures, calls view_check, a read-only tool offered to the page and not to the model, fetches from Bitbucket's address and from one that never resolves, grows once and shrinks back, and hands its report on. A host runs a view's code again when a conversation is reopened, so none of it writes or opens anything.
- **What opens something waits for a press.** A link, which opens Bitbucket as a view's links do, full screen and a labelled test message are tried on a press of their tile; a window, the clipboard and a link of the other scheme on a press under the details.
- **What a host only says it does is not yet working.** It says press to try until a press worked, and not here once one failed. Whether a link opened only the person can see, so where the host takes the link's press, the tile asks them, and says works or not here on their word. A capability the host leaves undeclared is not here, even where the check's own try of it got through, since a view never tries it (ADR-106); the report says the host passed it on.
- **What only a person can see, it asks**, and **what cannot be measured, it names.**

The check is laid out for the person who asked. It opens with a line and a tile for each thing a person notices bb's views do or not do: drawing, updates and actions, links, full screen and ask in chat, each a row of ADR-106's table. The tiles follow what bb's views ask of a host. A tile says works, partly, not here, press to try, did it work or checking, with a mark and a word, never colour alone; drawing is partly where a view's own call carries its data only up to a size, so a long diff cannot be drawn. Whether the model reads what a view hands it is no tile, since no view can tell. What stops every view is a warning above the tiles: an answer that never came, a client that told bb it displays no views, or a page and an answer from two builds of bb. The line says nothing is missing only once every tile works. A press opens what a tile means under the tiles, in place, and a second press closes it; a tile that is not here shows a view where the thing works beside one as it is in this app, a made-up example drawn with the views' styles, which cannot be pressed and which a screen reader skips for the sentence. The check needs nothing of what it measures: its marks and pictures are drawn shapes, and its tiles open without a call. Every measurement, the presses only a developer needs, and the report stay closed under Technical details.

The report leaves by every route, since the check cannot rely on the routes it tests: on the page, to copy; in the view's context; and through view_check to the server, where diagnose gives it back under check_report. It holds what the host declared, what each try found, everything the frame's policy stopped, and what the tiles said. It gets pasted into issues, so it holds no credential, pull request or person, and not Bitbucket's address, which is taken out of whatever a host repeats. It names the app, as the host named itself and by the frame's origin, and bb's release, so a picture of the check is enough to start on. It stays under the 16 KiB the server keeps, in memory, until it stops: of the host's changes of mode and size, and of what the policy stopped, it keeps the latest twenty and counts the rest.

A page and an answer from two builds of bb are said to differ, not which is the older. A client may keep a page for a session and draw later answers in it after bb was updated, or keep an answer and draw it again in the page of the bb it starts later. The check names both and asks for itself again.

A person whose view shows no buttons cannot tell bb's fault from their client's, and neither can whoever reads their issue. A client says more than it does, and a table of clients goes out of date with each release; a measurement taken in their client, at their version, answers it. The person who asks wants to know what their app does and what that costs them, and a wall of measurements answers only the developer.

## Not chosen

- **Reading what the client declares, in diagnose**: A declaration is what a client says, and the check exists because clients say more than they do.
- **The page drawn by every diagnose**: A question about a credential ran network tries and a ladder of calls up to 16 MiB, and ran them again whenever the conversation was reopened.
- **The check as a kind of show**: A host binds a page to a tool, and show's page must declare no network.
- **A tile for pictures**: A view's avatars travel in its data as embedded images, which MCP Apps' default policy for a view admits, so the tile would say works wherever a view draws. The check still reports whether one draws.
- **A tile that says working from what the host declared, or from a try the host did not declare**: The first is what the check exists to doubt, and the second promises what no view uses.
- **Every measurement open, as a table**: It answers the developer and loses everyone else, who are the ones asking.
- **The details in a popover, a dialog or full screen**: An inline frame cuts off what overlays it, and full screen is among the things measured.
- **A score, such as three of four**: The things are not alike: no links is a blemish, and no data leaves no view at all.
- **The server's address in the report**: The report is pasted into public issues, and an address names an organisation.
- **A table of clients and versions in the documentation, in place of a check**: It is out of date with each client's release, and says nothing of a client nobody tried.

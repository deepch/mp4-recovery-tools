# mp4recover product

mp4recover keeps as much playable video and audio as a broken MP4 still has, and it says plainly what went into the result and what was dropped. One engine serves the web service, the desktop apps, and the command line.

The name on screen is mp4recover. The repository is mp4-recovery-tools. The service domain is not chosen yet.

The live service and desktop UI follow [docs/ARCHITECTURE.md](ARCHITECTURE.md) when that file exists. This document does not choose a UI framework and does not describe how the server, the apps, or the engine are built. The preview below fixes the screen contents and the wording.

Scenario names in the log come from [docs/REPAIR-SCENARIOS.md](REPAIR-SCENARIOS.md) when that file exists.

## Three ways in

| Entry | How a file is chosen |
| --- | --- |
| Web service. This is the main product. | Browse. The service accepts the chosen file. |
| macOS, Windows, Linux | Browse. The chosen file is a local path. |
| Command line | `mp4recover repair input.mp4 -o output.mp4` |

How the file gets from the button to the engine is an architecture decision. For a person the order is the same: choose a file, wait, read the result.

## What the screen will not do

There is no percent complete. Until the engine finishes, the share that can be kept is unknown.

If bytes were dropped or a warning is present, the screen does not call the result whole, new, perfect, or lossless. The bar during work only shows that the job has not stopped. It does not promise a whole file.

If nothing was dropped and there are no warnings, the allowed sentence is: "No bytes were dropped, and there are no warnings."

A hard failure is not hidden behind an empty file. A file that is not an MP4 is not sent into repair.

## States

### Empty

No file yet. The screen shows the product name, a short line about what it does, and one primary action.

The service and the desktop app show Browse. There are no other required fields.

The command line with no input path prints a short usage note and does not create an output file. The usage note shows the same command: `mp4recover repair input.mp4 -o output.mp4`. A missing `-o` is the same: usage, and no output file.

### Reading

A file is chosen and the container is being read. The screen shows the file name and, once known, the size. Status: "Reading the container." There is no percent.

The command line prints the file name and the same sentence on the error stream. The output file is not ready.

### Repairing

The engine is building a playable fragment. The status changes to "Building a playable fragment." A thin bar has no numbers. Beside it: the result is not counted yet, and how much can be kept is known only at the end.

The command line prints the same sentence on the error stream, with no percent and no "almost done."

### Partial success

There is a file that can be played, and a report. For a recording that broke, this is the normal result, not a broken screen. Status: "Part of the file was saved" when bytes were dropped or a warning is present. If nothing was dropped and there are no warnings, the status is "No bytes were dropped, and there are no warnings."

The result screen opens. The command line prints the same report on standard output and writes the file at the `-o` path.

### Hard failure

The file looks like an MP4, but no playable video or audio is left. No output file is offered, and none counts as a result. Status: "Nothing to save." One short reason. Example: "The file has no intact samples left."

The service and the desktop app keep "Another file" and, if the engine had already chosen a scenario, "Scenario log." The command line prints the reason on the error stream and does not leave `-o` as a result.

### This is not an MP4

The input is not recognized as an MP4. Repair does not start, and no scenario is chosen. Status: "This is not an MP4." Explanation: "This file does not look like an MP4, so repair did not start."

There is no scenario log. The command line prints "This is not an MP4" on the error stream and does not create `-o`.

## One pass

| State | Service and desktop app | Command line |
| --- | --- | --- |
| Empty | Browse, no file | Usage, no output file |
| Reading | "Reading the container." | The same sentence, no file yet |
| Repairing | "Building a playable fragment." No percent. | The same sentence, no percent |
| Partial success | Result screen | Report and the file at `-o` |
| Hard failure | "Nothing to save." Nothing to download. | The reason, no result |
| This is not an MP4 | "This is not an MP4." Repair does not start. | The same sentence, no file |

On the service, partial success ends with a download. The desktop app shows the path of the saved file instead of a download. The report fields are the same.

## Result screen

Only for partial success. A hard failure and "this is not an MP4" do not show these fields: there is nothing to give back.

- **Output file.** On the service the download name is the source name with `.recovered` before the extension: `recording.mp4` becomes `recording.recovered.mp4`. The desktop app shows the path of the written file. The command line prints the `-o` path, which the person chose. It does not use the service suffix.
- **Estimated duration.** The label is always "estimate." It is not a promise that the timing matches the original.
- **Tracks.** How many video tracks and how many audio tracks are in the result. Codec, frame size, or sample rate sit beside them when the engine knows them. A track that could not be built is not in this list. It is named in a warning.
- **Dropped bytes.** How many source bytes did not enter the output. The number comes from the engine. Zero is shown as zero.
- **Warnings.** Each one on its own. Example: "The end was cut. The last part of the recording is not in the file."

## What a person can do next

- **Download.** Service only, and only after partial success. The button gives the output file and does not describe it as the original recording.
- **Open the path.** The desktop app shows where the file was written. There is no separate download.
- **Another file.** The service and the desktop app return to empty. The command line is run again with a new `input.mp4`.
- **Scenario log.** Which repair ran, in a short note. The log is there for partial success and for a hard failure when a scenario was chosen. It is not there during reading or repair. It is not there for "this is not an MP4," because repair did not start.

The command line has no buttons. The path, the report, and the scenario line are already printed.

## Service preview

The static screen a person would use on the site is [web/preview/index.html](../web/preview/index.html). Styles are next to it, in [web/preview/styles.css](../web/preview/styles.css). There is no build and no network.

The Preview switch at the bottom of the page shows three states with no backend:

| Position | What is on screen |
| --- | --- |
| Idle | No file selected. Browse. |
| Working | Building a fragment, with no percent. |
| Partial | An example in which part of the file was saved. |

The Partial example has an estimated duration, one video track, one audio track, dropped bytes, and a warning that the end was cut. It is a drawn report, not a parse of a file chosen with Browse. Browse can show the chosen name on this machine and sends nothing.

The same three states open at `index.html#idle`, `index.html#working`, and `index.html#done`.

Reading, repair, hard failure, and "this is not an MP4" are not separate switches in the preview. Their sentences are fixed above so the live UI repeats them instead of inventing new ones.

## What other documents own

- Server, apps, engine, and UI framework: [docs/ARCHITECTURE.md](ARCHITECTURE.md), when that file exists. The live UI follows it.
- The scenario catalog: [docs/REPAIR-SCENARIOS.md](REPAIR-SCENARIOS.md), when that file exists.
- Reader gaps: [docs/LIBRARY-GAP.md](LIBRARY-GAP.md), when that file exists.

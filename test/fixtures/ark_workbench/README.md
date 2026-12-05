# Verify the Ark workbench

Run these commands in PowerShell from the candidate checkout. Use Docker Desktop, Python, Node 24 or later, and Microsoft Edge. Start with a new fixture directory and unused ports.

```powershell
$sha = git rev-parse HEAD
$preview = ".tmp-ark-preview/review"
$project = "ark-workbench-review"
$fixture = "test/fixtures/ark_workbench"
python "$fixture/fixture.py" $preview init $sha 18438 18439
$compose = @("--project-directory", $preview, "--env-file", "$preview/preview.env", "-p", $project, "-f", "$fixture/compose.yaml")
docker compose @compose build
docker compose @compose up -d --no-build
npm.cmd install --prefix $preview --no-audit --no-fund playwright@1.65.2
$env:NODE_PATH = (Resolve-Path "$preview/node_modules").Path
node "$fixture/accept.cjs" $preview $project
```

The gateway publishes `http://127.0.0.1:18438/management.html#/ai-providers`. The board publishes `http://127.0.0.1:18439/`. Set different port arguments when either port is occupied. The three services use this Compose project's own containers and network. The gateway and controlled upstream share a network namespace so the existing Ark loopback endpoint rules apply. The quota hostname resolves to the fixture inside that namespace. The gateway trusts the fixture's generated certificate and refreshes the test plan through its normal management route before making public calls and after restart. Rates are seeded through the official rate parser with the checked-in embedding and audio documents and a controlled video rate table.

Run the connection checks in a second fresh preview directory with its own project name and port pair. Repeat setup through the `NODE_PATH` assignment and run `node "$fixture/connection.cjs" $preview $project`. The checks cover concurrent edits, primary key replacement, preserved settings after restart, and a saved model probe using a usable secondary credential when the first slot is empty.

## Drive the console yourself

The automated run starts from a clean Ark inventory and saves all seven public aliases using browser controls. For a manual run, initialize a fresh preview and skip the final Node command until after you save the aliases. The fixture creates disposable credentials in `login.json` under the preview directory. Copy the admin credential to your clipboard with this command.

```powershell
(Get-Content -Raw "$preview/login.json" | ConvertFrom-Json).admin | Set-Clipboard
```

Open **API upstream configuration**, then choose **Volcengine Ark**. At `0/0`, choose each of the four model category buttons and open **Add model**. At desktop and 390px, cancel and check that focus returns to **Add model**. Use **New → Volcengine Ark** to create the first PAYG model. Add the video model from the saved Plan connection's own **Add model** button. Compare with the **OpenAI Compatible** category in the same preview.

Use the following names and operations. Create the Plan and PAYG connections once each. Select the applicable saved connection for the other models.

| Category | Operation | Upstream model ID | Public alias | Connection |
| --- | --- | --- | --- | --- |
| Image | Image generation | `doubao-seedream-5.0-flash` | `design-seedream` | `preview-plan` |
| Embeddings | Text embeddings | `doubao-embedding-vision-251215` | `vector-text` | `preview-payg` |
| Embeddings | Multimodal embeddings | `doubao-embedding-vision-251215` | `vector-joint` | `preview-payg` |
| Video | Video generation | `doubao-seedance-2.0` | `studio-render` | `preview-plan` |
| Audio | Speech synthesis | `doubao-seed-tts-2.0` | `lab-tts` | `preview-plan` |
| Audio | File transcription | `doubao-seed-asr-2.0` | `lab-asr` | `preview-plan` |
| Audio | Realtime transcription | `doubao-seed-asr-2.0` | `lab-live` | `preview-plan` |

For the new Plan connection, enter `http://127.0.0.1:19999/api/plan/v3` and copy the `plan` field from `login.json`. For PAYG, enter `http://127.0.0.1:19999/api/v3` and copy the `payg` field. Leave prefixes empty so the alias is the public model ID. Switch categories after typing an alias and return to check the draft.

Reopen a saved model and select **Check catalog**. Close the editor and select **Test model** on the same row to run a probe with a saved credential. The automated run checks the Seedream probe's upstream ID, public alias, credential slot, and returned URL. It captures AFP and CNY rows at both widths, checks that action buttons leave the full identifiers and status visible, and toggles both protocols using touch and keyboard.

After saving the first image, run the following command to set a nondefault AFP policy and TTL, bind the fixture's read-only quota credentials, add a weighted primary key and a secondary key, set an allocation, and enable monitoring for the saved Plan connection.

```powershell
python "$fixture/fixture.py" $preview prepare image
```

Edit the Plan name. Reopen the connection and replace the primary key using `plan-replacement` from `login.json`. The controlled upstream accepts the replacement. After saving the rest of the aliases, run the seven public calls against those registrations.

```powershell
python "$fixture/fixture.py" $preview prepare all
node "$fixture/accept.cjs" $preview $project io
```

Run the I/O script once per fresh registration set. It disables the text embedding and video models after their first calls. The script checks that new calls and management probes are rejected, sibling models still work, and disabled registrations persist after the gateway restarts. The existing video task remains queryable and settles once. After checking attributed history and restarting the independent board, the script re-enables both models and makes a new call to each. Browser screenshots, layout measurements, and the WAV response stay under `evidence/`.

Stop this preview with `docker compose @compose stop`.

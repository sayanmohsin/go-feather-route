# Ubuntu power-box deployment

This recipe runs Ollama directly on an Ubuntu host, runs Go Feather Route in
Docker, and exposes both services to the tailnet with Tailscale Serve. The
services remain bound to `127.0.0.1` on the Ubuntu host; Tailscale is the only
network-facing boundary.

The example uses the existing `ollama-qwen3` and `ollama-nomic-embed` aliases.
Change the model variables in `deploy/power-box/.env` if the host uses other
models.

## 1. Prepare Ubuntu

Install Tailscale, Docker, and Ollama using their official installation
instructions. Confirm that the Ubuntu machine is authenticated to the same
tailnet as the Mac and that its MagicDNS name is `power-box`.

Install the models used by the checked-in gateway configuration:

```bash
ollama pull qwen3:4b
ollama pull nomic-embed-text
```

Keep Ollama on loopback. If Ollama is installed as a systemd service, create an
override with `sudo systemctl edit ollama.service`:

```ini
[Service]
Environment="OLLAMA_HOST=127.0.0.1:11434"
Environment="OLLAMA_NO_CLOUD=1"
```

Apply it and verify the local API:

```bash
sudo systemctl daemon-reload
sudo systemctl restart ollama
curl --fail http://127.0.0.1:11434/api/tags
```

`OLLAMA_NO_CLOUD=1` is optional; keep it when this machine should use only
locally installed models.

## 2. Start Go Feather Route

From a checkout of this repository on `power-box`:

```bash
cp deploy/power-box/.env.example deploy/power-box/.env
${EDITOR:-vi} deploy/power-box/.env
docker compose --env-file deploy/power-box/.env \
  -f deploy/power-box/compose.yaml up -d
```

The gateway is intentionally reachable only on the Ubuntu loopback interface:

```bash
curl --fail http://127.0.0.1:4000/health/liveliness
curl --fail \
  -H "Authorization: Bearer $(sed -n 's/^GOFEATHERROUTE_API_KEY=//p' deploy/power-box/.env)" \
  http://127.0.0.1:4000/v1/models
```

For a long-lived deployment, pin `GOFEATHERROUTE_IMAGE` to a released version
and update it deliberately. Do not put the gateway key in the Compose file or
the repository.

## 3. Expose both services to the tailnet

Enable HTTPS certificates for the tailnet if Tailscale asks for consent, then
create two tailnet-only Serve endpoints:

```bash
sudo tailscale serve --bg --https=443 http://127.0.0.1:4000
sudo tailscale serve --bg --https=8443 http://127.0.0.1:11434
sudo tailscale serve status
```

Do not use `tailscale funnel`. Serve is available within the tailnet; Funnel
would make the service public. Restrict the two ports further with your
tailnet ACL/grant policy if other tailnet devices should not have access.

The resulting endpoints are:

```text
Go Feather Route: https://power-box.<your-tailnet>.ts.net/v1
Ollama:          https://power-box.<your-tailnet>.ts.net:8443/v1
```

The exact MagicDNS suffix and URLs are printed by `tailscale serve status`.
Tailscale Serve terminates HTTPS and proxies to the loopback services.

## 4. Use it from the Mac

Use Go Feather as the normal OpenAI-compatible endpoint:

Replace `example` with your tailnet's MagicDNS suffix before running these
commands.

```bash
export OPENAI_BASE_URL=https://power-box.example.ts.net/v1
export OPENAI_API_KEY=replace-with-the-gateway-key
```

The available local aliases include `ollama-qwen3` and
`ollama-nomic-embed`. A direct request through the gateway looks like:

```bash
curl --fail \
  -H "Authorization: Bearer $OPENAI_API_KEY" \
  -H 'Content-Type: application/json' \
  "$OPENAI_BASE_URL/chat/completions" \
  -d '{"model":"ollama-qwen3","messages":[{"role":"user","content":"Say hello."}]}'
```

For applications that need Ollama itself, use the separate direct endpoint:

```bash
export OLLAMA_API_BASE=https://power-box.example.ts.net:8443/v1
```

Ollama does not provide an API-key boundary here; access is controlled by the
Tailscale tailnet policy. Keep the gateway key enabled for Go Feather clients.

## 5. Verify after reboot or upgrades

```bash
sudo systemctl is-active ollama
docker compose --env-file deploy/power-box/.env \
  -f deploy/power-box/compose.yaml ps
curl --fail http://127.0.0.1:4000/health/liveliness
sudo tailscale serve status
tailscale ping mac-device
```

Replace `mac-device` with the Mac's Tailscale device name. If the Mac cannot
connect, check the Tailscale ACL/grants, confirm the Mac and
`power-box` are both online, and test the local listeners before changing
firewall rules. Tailscale provides network connectivity, but the service must
still be listening on the target port.

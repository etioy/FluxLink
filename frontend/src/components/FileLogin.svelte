<script lang="ts">
  import type { FileLoginData } from '../lib/batchutil'
  let { origin, credentials = $bindable() }: { origin: string; credentials: FileLoginData } = $props()
</script>

<fieldset class="my-3 grid gap-2">
  <legend class="label break-all">{origin}</legend>
  <label>Username<input class="field" autocomplete="off" spellcheck="false" bind:value={credentials.user} /></label>
  <label>Password<input class="field" type="password" autocomplete="new-password" bind:value={credentials.password} /></label>
  {#if origin.startsWith('sftp:')}
    <label>Trusted SSH host fingerprint<input class="field" placeholder="SHA256:…" autocomplete="off" spellcheck="false" bind:value={credentials.pin} /></label>
    <p>Obtain this fingerprint from the server owner through a trusted channel.</p>
  {:else}
    <p>Leave both fields empty for anonymous FTPS. Use port 21 for explicit TLS or 990 for implicit TLS.</p>
  {/if}
</fieldset>

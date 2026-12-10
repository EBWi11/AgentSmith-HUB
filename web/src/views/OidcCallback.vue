<template>
  <main class="auth-shell">
    <section class="auth-card workspace-panel">
      <div class="auth-brand">
        <img src="/agentsmith-hub-logo.png" alt="AgentSmith HUB" width="2172" height="724">
      </div>
      <div class="auth-form" role="status">
        <h1 class="workspace-title">Completing sign-in…</h1>
      </div>
    </section>
  </main>
</template>

<script>
import { getUserManager } from '../api/oidc';
import { hubApi } from '../api';
export default {
  name: 'OidcCallback',
  async created() {    
    console.log('OIDC callback');
    try {
      const user = await getUserManager().signinRedirectCallback();
      const token = user?.id_token;
      if (token) {
        hubApi.setBearer(token);
        this.$router.replace('/app');
      } else {
        this.$router.replace('/');
      }
    } catch (e) {
      console.error('OIDC callback error', e);
      this.$router.replace('/');
    }
  }
};
</script>



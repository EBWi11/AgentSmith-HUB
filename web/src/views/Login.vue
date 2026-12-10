<template>
  <main class="auth-shell">
    <section class="auth-card workspace-panel" aria-labelledby="sign-in-title">
      <div class="auth-brand">
        <img src="/agentsmith-hub-logo.png" alt="AgentSmith HUB" width="2172" height="724">
      </div>
      <form class="auth-form" @submit.prevent="login">
        <h1 id="sign-in-title" class="workspace-title">Sign in</h1>
        <div>
          <label for="token">Token</label>
          <input
            id="token"
            v-model="token"
            class="workspace-field"
            name="token"
            type="password"
            autocomplete="current-password"
            required
          >
        </div>
        <p v-if="error" class="workspace-note" data-tone="error" role="alert">{{ error }}</p>
        <button type="submit" :disabled="loading" class="btn btn-primary btn-md">
          {{ loading ? 'Signing in…' : 'Sign in' }}
        </button>
        <button v-if="oidcEnabled" type="button" :disabled="loading" class="btn btn-secondary btn-md" @click="loginOIDC">
          Use Single Sign-On
        </button>
      </form>
    </section>
  </main>
</template>

<script>
import { hubApi } from '../api';
import { getUserManager, isOidcEnabled } from '../api/oidc';

export default {
  name: 'Login',
  data() {
    return {
      token: '',
      loading: false,
      error: null,
      oidcEnabled: isOidcEnabled(),
    };
  },
  created() {
    // 清除可能存在的刷新状态
    localStorage.removeItem('crazyRefreshActive');
    localStorage.removeItem('refreshCount');
    localStorage.removeItem('totalRefreshes');
  },
  methods: {
    async login() {
      this.loading = true;
      this.error = null;
      try {
        hubApi.setToken(this.token);
        await hubApi.verifyToken();
        this.$router.push('/dashboard');
      } catch (err) {
        hubApi.clearToken();
        this.error = 'Login failed. Please check your token.';
      } finally {
        this.loading = false;
      }
    },
    async loginOIDC() {
      this.loading = true;
      try {
        await getUserManager().signinRedirect();
      } catch (e) {
        this.error = 'OIDC Login failed. Please check your settings.';
        console.error(e);
      }
      finally {
        this.loading = false;
      }
    }
  }
};
</script>

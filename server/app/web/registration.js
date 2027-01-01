'use strict';

const registrationViews = (() => {
  const descriptions = {
    closed: 'La création de comptes est désactivée. Les comptes existants peuvent toujours se connecter.',
    invite: 'Un code d’invitation valide est requis pour créer un compte.',
    open: 'Toute personne qui accède au site peut créer un compte.',
  };

  function create({api, onError}) {
    const get = id => document.getElementById('registration-' + id);
    const loginForm = document.getElementById('login-form');
    const loginStatus = document.getElementById('login-error');
    const publicForm = get('form');
    const publicStatus = get('status');
    const adminStatus = get('admin-status');
    const invitationField = get('invitation-field');
    const invitationInput = get('invitation');
    const policy = get('policy');
    const policyForm = get('policy-form');
    const inviteForm = get('create-invite');
    const inviteList = get('invitation-list');
    const codeDialog = get('code-dialog');
    const code = get('code');
    const revokeDialog = get('revoke-dialog');
    const formatDate = new Intl.DateTimeFormat('fr-CH', {dateStyle:'medium', timeStyle:'short'});
    let publicMode, publicRequest, account, policyMode, adminRequest, revokeId;
    let adminVisible = false;
    let copying = false;
    let expiryTimer;
    let invitations = [];
    let nextOffset = null;
    const inviteRef = id => 'Invitation ' + id.slice(0, 8);

    function togglePublic(open) {
      loginForm.hidden = open;
      publicForm.hidden = !open;
      get('open').hidden = open || !publicMode || publicMode === 'closed';
      invitationField.hidden = publicMode !== 'invite';
      invitationInput.required = !invitationField.hidden;
      if (invitationField.hidden) invitationInput.value = '';
    }

    function resetPublic() {
      publicRequest?.abort();
      publicRequest = null;
      publicForm.reset();
      publicStatus.textContent = '';
      get('submit').disabled = false;
      get('cancel').disabled = false;
      togglePublic(false);
    }

    function showPublic() {
      publicMode = null;
      resetPublic();
      const controller = new AbortController();
      publicRequest = controller;
      api('auth/registration', {signal:controller.signal}).then(data => {
        if (publicRequest !== controller) return;
        publicMode = Object.hasOwn(descriptions, data?.mode) ? data.mode : null;
        togglePublic(false);
      }).catch(() => {}).finally(() => {
        if (publicRequest === controller) publicRequest = null;
      });
    }

    get('open').addEventListener('click', () => {
      document.getElementById('login-pass').value = '';
      publicStatus.textContent = '';
      togglePublic(true);
      get('title').focus();
    });
    get('cancel').addEventListener('click', () => {
      resetPublic();
      get('open').focus();
    });
    publicForm.addEventListener('submit', async event => {
      event.preventDefault();
      if (publicRequest || !publicMode || publicMode === 'closed') return;
      const {username,password,invitation} = Object.fromEntries(new FormData(publicForm));
      const input = {username,password};
      if (publicMode === 'invite') input.invitation = invitation.trim();
      const controller = new AbortController();
      publicRequest = controller;
      get('submit').disabled = true;
      get('cancel').disabled = true;
      publicStatus.textContent = 'Création du compte…';
      try {
        const result = await api('auth/register', {method:'POST', body:JSON.stringify(input), signal:controller.signal});
        if (publicRequest !== controller) return;
        resetPublic();
        document.getElementById('login-user').value = result.username;
        loginStatus.textContent = 'Compte créé. Connectez-vous avec votre identifiant et votre mot de passe.';
        document.getElementById('login-pass').focus();
      } catch (error) {
        if (publicRequest !== controller) return;
        if (error.status === 403) {
          try {
            const current = await api('auth/registration', {signal:controller.signal});
            if (publicRequest !== controller) return;
            if (current?.mode === 'closed') {
              publicMode = 'closed';
              resetPublic();
              loginStatus.textContent = 'La création de comptes est fermée.';
              document.getElementById('login-user').focus();
              return;
            }
            if (Object.hasOwn(descriptions, current?.mode) && current.mode !== publicMode) {
              publicMode = current.mode;
              togglePublic(true);
              publicStatus.textContent = 'Les conditions d’inscription ont changé. Vérifiez le formulaire.';
              return;
            }
          } catch {
            if (publicRequest !== controller) return;
          }
          publicStatus.textContent = publicMode === 'invite'
            ? 'Code d’invitation invalide, expiré, déjà utilisé ou révoqué.'
            : 'La création du compte est momentanément indisponible.';
        } else {
          publicStatus.textContent = error.status === 409 ? 'Cet identifiant est indisponible. Choisissez-en un autre.' : error.message;
        }
      } finally {
        if (publicRequest === controller) {
          publicRequest = null;
          get('submit').disabled = false;
          get('cancel').disabled = false;
        }
      }
    });

    function clearCode() {
      code.value = '';
      get('code-reference').textContent = '';
      copying = false;
      get('copy-code').disabled = false;
      get('copy-status').textContent = '';
      if (codeDialog.open) codeDialog.close();
    }

    function applyPolicy(mode) {
      if (!Object.hasOwn(descriptions, mode)) throw new Error('La politique d’inscription est indisponible.');
      policyMode = mode;
      policy.value = mode;
      get('policy-description').textContent = descriptions[mode];
    }

    function showInvitations(page, append = false) {
      invitations = append ? [...invitations, ...page.invitations.filter(item => !invitations.some(existing => existing.id === item.id))] : page.invitations;
      nextOffset = Number.isSafeInteger(page.nextOffset) ? page.nextOffset : null;
      renderInvitations();
    }

    function renderInvitations() {
      clearTimeout(expiryTimer);
      inviteList.replaceChildren();
      const now = Date.now();
      let earliest = Infinity;
      for (const item of invitations) {
        const li = document.createElement('li');
        const text = document.createElement('span');
        const active = !item.usedAtMs && !item.revokedAtMs && item.expiresAtMs > now;
        text.textContent = inviteRef(item.id) + ' · créée le ' + formatDate.format(item.createdAtMs) + ' · expiration le ' + formatDate.format(item.expiresAtMs);
        const state = document.createElement('strong');
        state.textContent = item.usedAtMs ? 'Utilisée' : item.revokedAtMs ? 'Révoquée' : active ? 'Disponible' : 'Expirée';
        li.append(state, text);
        if (active) {
          earliest = Math.min(earliest, item.expiresAtMs);
          const button = document.createElement('button');
          button.type = 'button';
          button.className = 'secondary';
          button.textContent = 'Révoquer';
          button.setAttribute('aria-label', 'Révoquer ' + inviteRef(item.id).toLowerCase());
          button.addEventListener('click', () => {
            revokeId = item.id;
            get('revoke-reference').textContent = inviteRef(item.id);
            revokeDialog.showModal();
          });
          li.append(button);
        }
        inviteList.append(li);
      }
      if (!invitations.length) {
        const empty = document.createElement('li');
        empty.textContent = 'Aucune invitation.';
        inviteList.append(empty);
      }
      if (Number.isFinite(earliest)) {
        expiryTimer = setTimeout(renderInvitations, Math.min(earliest - now + 1, 2_147_483_647));
      }
      get('invitations').hidden = false;
      get('invitations-more').hidden = nextOffset === null;
      syncAdminControls();
    }

    function syncAdminControls() {
      policy.disabled = Boolean(adminRequest) || !policyMode;
      get('policy-save').disabled = policy.disabled || policy.value === policyMode;
      get('invitations-more').disabled = Boolean(adminRequest);
      for (const button of [inviteForm.querySelector('button'), ...inviteList.querySelectorAll('button')]) {
        button.disabled = Boolean(adminRequest);
      }
    }

    async function runAdmin(action, loading) {
      if (!account || !adminVisible || adminRequest) return;
      const controller = new AbortController();
      adminRequest = controller;
      const live = () => adminRequest === controller && adminVisible;
      get('admin-retry').hidden = true;
      adminStatus.textContent = loading;
      syncAdminControls();
      try {
        await action(controller.signal, live);
      } catch (error) {
        if (!live()) return;
        if (error.status === 403) {
          setAdminVisible(false);
          get('admin').hidden = true;
          document.getElementById('tab-settings-personal').click();
        } else {
          onError(error, adminStatus);
          if (live()) get('admin-retry').hidden = false;
        }
      } finally {
        if (adminRequest === controller) {
          adminRequest = null;
          syncAdminControls();
        }
      }
    }

    function refreshAdmin() {
      return runAdmin(async (signal, live) => {
        const [current, list] = await Promise.all([
          api('admin/registration', {signal}),
          api('admin/invitations', {signal}),
        ]);
        if (!live()) return;
        applyPolicy(current.mode);
        showInvitations(list);
        adminStatus.textContent = '';
      }, 'Chargement des inscriptions…');
    }

    function setAdminVisible(visible) {
      if (adminVisible === visible) return;
      adminVisible = visible;
      get('admin').hidden = !visible;
      if (visible) refreshAdmin();
      else {
        adminRequest?.abort();
        adminRequest = null;
        clearTimeout(expiryTimer);
        policyMode = null;
        policyForm.reset();
        inviteForm.reset();
        inviteList.replaceChildren();
        invitations = [];
        nextOffset = null;
        get('invitations').hidden = true;
        clearCode();
        if (revokeDialog.open) revokeDialog.close();
        revokeId = null;
        adminStatus.textContent = '';
      }
    }

    function setAccount(next) {
      if (account === next) return;
      setAdminVisible(false);
      account = next;
      publicMode = null;
      resetPublic();
    }

    policy.addEventListener('change', () => {
      get('policy-description').textContent = descriptions[policy.value];
      syncAdminControls();
    });
    get('admin-retry').addEventListener('click', refreshAdmin);
    get('invitations-more').addEventListener('click', () => {
      if (nextOffset === null) return;
      runAdmin(async (signal, live) => {
        const list = await api('admin/invitations?offset=' + nextOffset, {signal});
        if (!live()) return;
        showInvitations(list, true);
        adminStatus.textContent = '';
      }, 'Chargement des invitations…');
    });
    policyForm.addEventListener('submit', event => {
      event.preventDefault();
      runAdmin(async (signal, live) => {
        const data = await api('admin/registration', {method:'PUT', body:JSON.stringify({mode:policy.value}), signal});
        if (!live()) return;
        applyPolicy(data.mode);
        adminStatus.textContent = 'Politique enregistrée.';
      }, 'Enregistrement de la politique…');
    });
    inviteForm.addEventListener('submit', event => {
      event.preventDefault();
      runAdmin(async (signal, live) => {
        const data = await api('admin/invitations', {method:'POST',
          body:JSON.stringify({expiresInHours:get('expiry').valueAsNumber}), signal});
        if (!live()) return;
        code.value = data.code;
        get('code-reference').textContent = inviteRef(data.id);
        codeDialog.showModal();
        adminStatus.textContent = 'Invitation créée.';
        const list = await api('admin/invitations', {signal});
        if (live()) showInvitations(list);
      }, 'Création de l’invitation…');
    });
    revokeDialog.addEventListener('close', () => {
      if (!revokeDialog.open) {
        revokeId = null;
        get('revoke-reference').textContent = '';
      }
    });
    get('confirm-revoke').addEventListener('click', () => {
      const id = revokeId;
      if (!id) return;
      revokeDialog.close();
      runAdmin(async (signal, live) => {
        await api('admin/invitations/' + encodeURIComponent(id), {method:'DELETE', signal});
        if (!live()) return;
        invitations = invitations.map(item => item.id === id ? {...item, revokedAtMs:Date.now()} : item);
        renderInvitations();
        adminStatus.textContent = 'Invitation révoquée.';
      }, 'Révocation de l’invitation…');
    });
    get('copy-code').addEventListener('click', async () => {
      if (copying || !code.value) return;
      copying = true;
      get('copy-code').disabled = true;
      const value = code.value;
      try {
        await navigator.clipboard.writeText(value);
        if (code.value !== value) return;
        clearCode();
        adminStatus.textContent = 'Code copié.';
      } catch {
        if (code.value !== value) return;
        get('copy-status').textContent = 'La copie automatique est indisponible. Copiez le code sélectionné.';
        code.select();
        copying = false;
        get('copy-code').disabled = false;
      }
    });
    code.addEventListener('copy', () => {
      const value = code.value;
      if (!value || code.selectionStart !== 0 || code.selectionEnd !== value.length) return;
      setTimeout(() => {
        if (code.value !== value) return;
        clearCode();
        adminStatus.textContent = 'Code copié.';
      }, 0);
    });
    codeDialog.addEventListener('close', () => { if (!codeDialog.open) clearCode(); });
    window.addEventListener('pagehide', clearCode);
    return {showPublic, setAccount, setAdminVisible};
  }

  return {create};
})();

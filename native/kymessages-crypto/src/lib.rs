//! C ABI over vodozemac 0.11.2 (Olm and Megolm) for the KyMessages Linux client.
//!
//! The operations mirror the Android JNI crate and `KyMessages-Native/web/crypto`: keys,
//! ciphertexts and signatures cross as unpadded base64, pickles are encrypted under a 32-byte
//! key the caller owns. No protocol logic, network or storage lives here.
//!
//! Conventions: a function that can fail takes `err`, sets it to an owned message on failure and
//! returns null / -1. Every returned string is freed with `kyv_string_free`. Objects are opaque
//! pointers with one owner; the caller serialises access to each object.

use std::collections::BTreeMap;
use std::ffi::{CStr, CString, c_char, c_int};
use std::panic::{AssertUnwindSafe, catch_unwind};

use vodozemac::megolm::{
    ExportedSessionKey, GroupSession, GroupSessionPickle, InboundGroupSession,
    InboundGroupSessionPickle, MegolmMessage, SessionConfig as MegolmConfig, SessionKey,
};
use vodozemac::olm::{
    Account, AccountPickle, OlmMessage, Session, SessionConfig as OlmConfig, SessionPickle,
};
use vodozemac::{
    Curve25519PublicKey, Ed25519PublicKey, Ed25519Signature, base64_decode, base64_encode,
};
use zeroize::Zeroize;

type Res<T> = Result<T, String>;

fn es(e: impl std::fmt::Display) -> String {
    e.to_string()
}

/// # Safety: `p` is null or a NUL-terminated string valid for the call.
unsafe fn arg<'a>(p: *const c_char) -> Res<&'a str> {
    if p.is_null() {
        return Err("null argument".into());
    }
    unsafe { CStr::from_ptr(p) }.to_str().map_err(es)
}

/// # Safety: `p` is null or points to 32 readable bytes.
unsafe fn key32(p: *const u8) -> Res<zeroize::Zeroizing<[u8; 32]>> {
    if p.is_null() {
        return Err("null pickle key".into());
    }
    let mut k = zeroize::Zeroizing::new([0u8; 32]);
    unsafe { std::ptr::copy_nonoverlapping(p, k.as_mut_ptr(), 32) };
    Ok(k)
}

fn curve(key: &str) -> Res<Curve25519PublicKey> {
    Curve25519PublicKey::from_base64(key).map_err(es)
}

/// # Safety: `err` is null or writable.
unsafe fn guard<T>(err: *mut *mut c_char, bad: T, f: impl FnOnce() -> Res<T>) -> T {
    let msg = match catch_unwind(AssertUnwindSafe(f)) {
        Ok(Ok(v)) => return v,
        Ok(Err(e)) => e,
        Err(_) => "native crypto panic".to_string(),
    };
    if !err.is_null() {
        let c = CString::new(msg.replace('\0', " ")).unwrap_or_default();
        unsafe { *err = c.into_raw() };
    }
    bad
}

fn out(s: String) -> Res<*mut c_char> {
    CString::new(s).map(CString::into_raw).map_err(es)
}

fn boxed<T>(v: T) -> *mut T {
    Box::into_raw(Box::new(v))
}

fn keys_json(keys: impl IntoIterator<Item = (String, Curve25519PublicKey)>) -> String {
    let map: BTreeMap<String, String> =
        keys.into_iter().map(|(id, k)| (id, k.to_base64())).collect();
    serde_json::json!(map).to_string()
}

macro_rules! obj {
    ($p:expr) => {
        $p.as_mut().ok_or_else(|| "closed crypto object".to_string())?
    };
}

/// Generates `fn(obj, err) -> char*`.
macro_rules! getter {
    ($name:ident, $t:ty, |$o:ident| $body:expr) => {
        /// # Safety: see the module conventions.
        #[unsafe(no_mangle)]
        pub unsafe extern "C" fn $name(o: *mut $t, err: *mut *mut c_char) -> *mut c_char {
            unsafe {
                guard(err, std::ptr::null_mut(), || {
                    let $o = obj!(o);
                    out($body?)
                })
            }
        }
    };
}

/// Generates `fn(obj, text, err) -> char*`.
macro_rules! text_op {
    ($name:ident, $t:ty, |$o:ident, $s:ident| $body:expr) => {
        /// # Safety: see the module conventions.
        #[unsafe(no_mangle)]
        pub unsafe extern "C" fn $name(
            o: *mut $t,
            text: *const c_char,
            err: *mut *mut c_char,
        ) -> *mut c_char {
            unsafe {
                guard(err, std::ptr::null_mut(), || {
                    let $o = obj!(o);
                    let $s = arg(text)?;
                    out($body?)
                })
            }
        }
    };
}

/// Generates pickle, unpickle and free for one object type.
macro_rules! pickled {
    ($pickle:ident, $unpickle:ident, $free:ident, $t:ty, $p:ty) => {
        /// # Safety: see the module conventions.
        #[unsafe(no_mangle)]
        pub unsafe extern "C" fn $pickle(
            o: *mut $t,
            key: *const u8,
            err: *mut *mut c_char,
        ) -> *mut c_char {
            unsafe {
                guard(err, std::ptr::null_mut(), || {
                    let k = key32(key)?;
                    out(obj!(o).pickle().encrypt(&k))
                })
            }
        }
        /// # Safety: see the module conventions.
        #[unsafe(no_mangle)]
        pub unsafe extern "C" fn $unpickle(
            pickle: *const c_char,
            key: *const u8,
            err: *mut *mut c_char,
        ) -> *mut $t {
            unsafe {
                guard(err, std::ptr::null_mut(), || {
                    let k = key32(key)?;
                    let p = <$p>::from_encrypted(arg(pickle)?, &k).map_err(es)?;
                    Ok(boxed(<$t>::from_pickle(p)))
                })
            }
        }
        /// # Safety: `o` is null or came from this library and is not used again.
        #[unsafe(no_mangle)]
        pub unsafe extern "C" fn $free(o: *mut $t) {
            if !o.is_null() {
                let _ = catch_unwind(AssertUnwindSafe(|| drop(unsafe { Box::from_raw(o) })));
            }
        }
    };
}

/// # Safety: `s` is null or came from this library and is not used again. The bytes are wiped.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_string_free(s: *mut c_char) {
    if !s.is_null() {
        let mut b = unsafe { CString::from_raw(s) }.into_bytes();
        b.zeroize();
    }
}

/// Returns 1 only for a valid signature.
/// # Safety: see the module conventions.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_verify_ed25519(
    key: *const c_char,
    message: *const c_char,
    signature: *const c_char,
) -> c_int {
    unsafe {
        guard(std::ptr::null_mut(), 0, || {
            let pk = Ed25519PublicKey::from_base64(arg(key)?).map_err(es)?;
            let sig = Ed25519Signature::from_base64(arg(signature)?).map_err(es)?;
            Ok(c_int::from(pk.verify(arg(message)?.as_bytes(), &sig).is_ok()))
        })
    }
}

// --- Olm account ---

pickled!(kyv_account_pickle, kyv_account_unpickle, kyv_account_free, Account, AccountPickle);

#[unsafe(no_mangle)]
pub extern "C" fn kyv_account_new() -> *mut Account {
    catch_unwind(|| boxed(Account::new())).unwrap_or(std::ptr::null_mut())
}

getter!(kyv_account_ed25519, Account, |a| Ok::<_, String>(a.ed25519_key().to_base64()));
getter!(kyv_account_curve25519, Account, |a| Ok::<_, String>(a.curve25519_key().to_base64()));
getter!(kyv_account_one_time_keys, Account, |a| Ok::<_, String>(keys_json(
    a.one_time_keys().into_iter().map(|(id, k)| (id.to_base64(), k))
)));
getter!(kyv_account_fallback_key, Account, |a| Ok::<_, String>(keys_json(
    a.fallback_key().into_iter().map(|(id, k)| (id.to_base64(), k))
)));
text_op!(kyv_account_sign, Account, |a, m| Ok::<_, String>(a.sign(m).to_base64()));

/// # Safety: see the module conventions.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_account_max_one_time_keys(a: *mut Account) -> c_int {
    unsafe {
        guard(std::ptr::null_mut(), -1, || {
            c_int::try_from(obj!(a).max_number_of_one_time_keys()).map_err(es)
        })
    }
}

/// # Safety: see the module conventions.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_account_generate_one_time_keys(a: *mut Account, n: c_int) -> c_int {
    unsafe {
        guard(std::ptr::null_mut(), -1, || {
            obj!(a).generate_one_time_keys(usize::try_from(n).map_err(es)?);
            Ok(0)
        })
    }
}

/// # Safety: see the module conventions.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_account_generate_fallback_key(a: *mut Account) -> c_int {
    unsafe {
        guard(std::ptr::null_mut(), -1, || {
            obj!(a).generate_fallback_key();
            Ok(0)
        })
    }
}

/// # Safety: see the module conventions.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_account_mark_published(a: *mut Account) -> c_int {
    unsafe {
        guard(std::ptr::null_mut(), -1, || {
            obj!(a).mark_keys_as_published();
            Ok(0)
        })
    }
}

/// # Safety: see the module conventions.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_account_outbound(
    a: *mut Account,
    identity_key: *const c_char,
    one_time_key: *const c_char,
    err: *mut *mut c_char,
) -> *mut Session {
    unsafe {
        guard(err, std::ptr::null_mut(), || {
            obj!(a)
                .create_outbound_session(
                    OlmConfig::version_1(),
                    curve(arg(identity_key)?)?,
                    curve(arg(one_time_key)?)?,
                )
                .map(boxed)
                .map_err(es)
        })
    }
}

/// Creates a session from a pre-key message and stores its plaintext in `plaintext`.
/// # Safety: see the module conventions; `plaintext` is writable.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_account_inbound(
    a: *mut Account,
    identity_key: *const c_char,
    ciphertext: *const c_char,
    plaintext: *mut *mut c_char,
    err: *mut *mut c_char,
) -> *mut Session {
    unsafe {
        guard(err, std::ptr::null_mut(), || {
            if plaintext.is_null() {
                return Err("null argument".into());
            }
            let bytes = base64_decode(arg(ciphertext)?).map_err(es)?;
            let OlmMessage::PreKey(m) = OlmMessage::from_parts(0, &bytes).map_err(es)? else {
                return Err("not a pre-key message".into());
            };
            let r = obj!(a)
                .create_inbound_session(OlmConfig::version_1(), curve(arg(identity_key)?)?, &m)
                .map_err(es)?;
            *plaintext = out(String::from_utf8(r.plaintext).map_err(es)?)?;
            Ok(boxed(r.session))
        })
    }
}

// --- Olm session ---

pickled!(kyv_session_pickle, kyv_session_unpickle, kyv_session_free, Session, SessionPickle);
getter!(kyv_session_id, Session, |s| Ok::<_, String>(s.session_id()));

/// Stores the Olm message type (0 pre-key, 1 normal) in `kind`.
/// # Safety: see the module conventions; `kind` is writable.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_session_encrypt(
    s: *mut Session,
    plaintext: *const c_char,
    kind: *mut c_int,
    err: *mut *mut c_char,
) -> *mut c_char {
    unsafe {
        guard(err, std::ptr::null_mut(), || {
            if kind.is_null() {
                return Err("null argument".into());
            }
            let (t, bytes) = obj!(s).encrypt(arg(plaintext)?).map_err(es)?.to_parts();
            *kind = c_int::try_from(t).map_err(es)?;
            out(base64_encode(bytes))
        })
    }
}

/// # Safety: see the module conventions.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_session_decrypt(
    s: *mut Session,
    kind: c_int,
    ciphertext: *const c_char,
    err: *mut *mut c_char,
) -> *mut c_char {
    unsafe {
        guard(err, std::ptr::null_mut(), || {
            let bytes = base64_decode(arg(ciphertext)?).map_err(es)?;
            let m = OlmMessage::from_parts(usize::try_from(kind).map_err(es)?, &bytes).map_err(es)?;
            out(String::from_utf8(obj!(s).decrypt(&m).map_err(es)?).map_err(es)?)
        })
    }
}

// --- Megolm outbound ---

pickled!(kyv_group_pickle, kyv_group_unpickle, kyv_group_free, GroupSession, GroupSessionPickle);

#[unsafe(no_mangle)]
pub extern "C" fn kyv_group_new() -> *mut GroupSession {
    catch_unwind(|| boxed(GroupSession::new(MegolmConfig::version_1())))
        .unwrap_or(std::ptr::null_mut())
}

getter!(kyv_group_id, GroupSession, |g| Ok::<_, String>(g.session_id()));
getter!(kyv_group_key, GroupSession, |g| Ok::<_, String>(g.session_key().to_base64()));
text_op!(kyv_group_encrypt, GroupSession, |g, t| Ok::<_, String>(g.encrypt(t).to_base64()));

/// # Safety: see the module conventions.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_group_index(g: *mut GroupSession) -> i64 {
    unsafe { guard(std::ptr::null_mut(), -1, || Ok(i64::from(obj!(g).message_index()))) }
}

// --- Megolm inbound ---

pickled!(
    kyv_inbound_pickle,
    kyv_inbound_unpickle,
    kyv_inbound_free,
    InboundGroupSession,
    InboundGroupSessionPickle
);

/// # Safety: see the module conventions.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_inbound_new(
    session_key: *const c_char,
    err: *mut *mut c_char,
) -> *mut InboundGroupSession {
    unsafe {
        guard(err, std::ptr::null_mut(), || {
            let k = SessionKey::from_base64(arg(session_key)?).map_err(es)?;
            Ok(boxed(InboundGroupSession::new(&k, MegolmConfig::version_1())))
        })
    }
}

/// # Safety: see the module conventions.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_inbound_import(
    exported: *const c_char,
    err: *mut *mut c_char,
) -> *mut InboundGroupSession {
    unsafe {
        guard(err, std::ptr::null_mut(), || {
            let k = ExportedSessionKey::from_base64(arg(exported)?).map_err(es)?;
            Ok(boxed(InboundGroupSession::import(&k, MegolmConfig::version_1())))
        })
    }
}

getter!(kyv_inbound_id, InboundGroupSession, |g| Ok::<_, String>(g.session_id()));
getter!(kyv_inbound_export, InboundGroupSession, |g| Ok::<_, String>(
    g.export_at_first_known_index().to_base64()
));

/// # Safety: see the module conventions.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_inbound_first_index(g: *mut InboundGroupSession) -> i64 {
    unsafe { guard(std::ptr::null_mut(), -1, || Ok(i64::from(obj!(g).first_known_index()))) }
}

/// Stores the message's ratchet index in `index`.
/// # Safety: see the module conventions; `index` is writable.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn kyv_inbound_decrypt(
    g: *mut InboundGroupSession,
    ciphertext: *const c_char,
    index: *mut i64,
    err: *mut *mut c_char,
) -> *mut c_char {
    unsafe {
        guard(err, std::ptr::null_mut(), || {
            if index.is_null() {
                return Err("null argument".into());
            }
            let m = MegolmMessage::from_base64(arg(ciphertext)?).map_err(es)?;
            let d = obj!(g).decrypt(&m).map_err(es)?;
            *index = i64::from(d.message_index);
            out(String::from_utf8(d.plaintext).map_err(es)?)
        })
    }
}

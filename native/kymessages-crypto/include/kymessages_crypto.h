/* C ABI of native/kymessages-crypto (vodozemac 0.11.2). See src/lib.rs for the conventions. */
#ifndef KYMESSAGES_CRYPTO_H
#define KYMESSAGES_CRYPTO_H
#include <stdint.h>

typedef struct kyv_account kyv_account;
typedef struct kyv_session kyv_session;
typedef struct kyv_group kyv_group;
typedef struct kyv_inbound kyv_inbound;

void kyv_string_free(char *s);
int kyv_verify_ed25519(const char *key, const char *message, const char *signature);

kyv_account *kyv_account_new(void);
void kyv_account_free(kyv_account *a);
char *kyv_account_pickle(kyv_account *a, const uint8_t *key, char **err);
kyv_account *kyv_account_unpickle(const char *pickle, const uint8_t *key, char **err);
char *kyv_account_ed25519(kyv_account *a, char **err);
char *kyv_account_curve25519(kyv_account *a, char **err);
char *kyv_account_one_time_keys(kyv_account *a, char **err);
char *kyv_account_fallback_key(kyv_account *a, char **err);
char *kyv_account_sign(kyv_account *a, const char *message, char **err);
int kyv_account_max_one_time_keys(kyv_account *a);
int kyv_account_generate_one_time_keys(kyv_account *a, int n);
int kyv_account_generate_fallback_key(kyv_account *a);
int kyv_account_mark_published(kyv_account *a);
kyv_session *kyv_account_outbound(kyv_account *a, const char *identity_key, const char *one_time_key, char **err);
kyv_session *kyv_account_inbound(kyv_account *a, const char *identity_key, const char *ciphertext, char **plaintext, char **err);

void kyv_session_free(kyv_session *s);
char *kyv_session_pickle(kyv_session *s, const uint8_t *key, char **err);
kyv_session *kyv_session_unpickle(const char *pickle, const uint8_t *key, char **err);
char *kyv_session_id(kyv_session *s, char **err);
char *kyv_session_encrypt(kyv_session *s, const char *plaintext, int *kind, char **err);
char *kyv_session_decrypt(kyv_session *s, int kind, const char *ciphertext, char **err);

kyv_group *kyv_group_new(void);
void kyv_group_free(kyv_group *g);
char *kyv_group_pickle(kyv_group *g, const uint8_t *key, char **err);
kyv_group *kyv_group_unpickle(const char *pickle, const uint8_t *key, char **err);
char *kyv_group_id(kyv_group *g, char **err);
char *kyv_group_key(kyv_group *g, char **err);
char *kyv_group_encrypt(kyv_group *g, const char *plaintext, char **err);
int64_t kyv_group_index(kyv_group *g);

kyv_inbound *kyv_inbound_new(const char *session_key, char **err);
kyv_inbound *kyv_inbound_import(const char *exported, char **err);
void kyv_inbound_free(kyv_inbound *g);
char *kyv_inbound_pickle(kyv_inbound *g, const uint8_t *key, char **err);
kyv_inbound *kyv_inbound_unpickle(const char *pickle, const uint8_t *key, char **err);
char *kyv_inbound_id(kyv_inbound *g, char **err);
char *kyv_inbound_export(kyv_inbound *g, char **err);
int64_t kyv_inbound_first_index(kyv_inbound *g);
char *kyv_inbound_decrypt(kyv_inbound *g, const char *ciphertext, int64_t *index, char **err);

#endif

#ifndef QUIETDESK_TAILNET_H
#define QUIETDESK_TAILNET_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

char *qd_tailnet_start(const char *cfg_json);
char *qd_tailnet_request(uint64_t handle, const char *req_json);
void qd_tailnet_stop(uint64_t handle);
void qd_tailnet_free_string(char *ptr);

#ifdef __cplusplus
}
#endif

#endif

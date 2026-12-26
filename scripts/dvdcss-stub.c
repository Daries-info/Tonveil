/*
 * Copyright (c) 2026 Daries.info
 * SPDX-License-Identifier: 0BSD
 *
 * Permission to use, copy, modify, and/or distribute this software for any
 * purpose with or without fee is hereby granted.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH
 * REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY
 * AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR ANY SPECIAL, DIRECT,
 * INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES WHATSOEVER RESULTING FROM
 * LOSS OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR
 * OTHER TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION WITH THE USE OR
 * PERFORMANCE OF THIS SOFTWARE.
 */

/*
 * Stands in for libdvdcss in the container image. ffmpeg is linked against
 * libdvdread, which needs a library of this name to load. This one decrypts
 * nothing: a disc cannot be opened, so none of the other functions is ever
 * reached with a valid handle.
 */
#include <stddef.h>

typedef struct dvdcss_s *dvdcss_t;

dvdcss_t dvdcss_open(const char *target) {
	(void)target;
	return NULL;
}

dvdcss_t dvdcss_open_stream(void *stream, void *callbacks) {
	(void)stream;
	(void)callbacks;
	return NULL;
}

int dvdcss_close(dvdcss_t dvdcss) {
	(void)dvdcss;
	return -1;
}

int dvdcss_seek(dvdcss_t dvdcss, int blocks, int flags) {
	(void)dvdcss;
	(void)blocks;
	(void)flags;
	return -1;
}

int dvdcss_read(dvdcss_t dvdcss, void *buffer, int blocks, int flags) {
	(void)dvdcss;
	(void)buffer;
	(void)blocks;
	(void)flags;
	return -1;
}

int dvdcss_readv(dvdcss_t dvdcss, void *iovec, int blocks, int flags) {
	(void)dvdcss;
	(void)iovec;
	(void)blocks;
	(void)flags;
	return -1;
}

const char *dvdcss_error(const dvdcss_t dvdcss) {
	(void)dvdcss;
	return "decryption is not available";
}

int dvdcss_is_scrambled(dvdcss_t dvdcss) {
	(void)dvdcss;
	return 0;
}

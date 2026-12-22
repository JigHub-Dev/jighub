/* Hash FNV-1a de 32 bits para cadenas. */
#include <stdint.h>
#include <stdio.h>
#include <string.h>

#define FNV_OFFSET 2166136261u
#define FNV_PRIMO 16777619u

uint32_t fnv1a(const char *texto) {
    uint32_t h = FNV_OFFSET;
    for (size_t i = 0; i < strlen(texto); i++) {
        h ^= (unsigned char)texto[i];
        h *= FNV_PRIMO;
    }
    return h;
}

int main(int argc, char **argv) {
    for (int i = 1; i < argc; i++) {
        printf("%08x  %s\n", fnv1a(argv[i]), argv[i]);
    }
    return 0;
}

#ifndef STR_H
#define STR_H
typedef struct { const char *p; int len; } StrSlice;
int str_eq(StrSlice a, StrSlice b);
int str_split(StrSlice s, char sep, StrSlice *out, int max);
#endif

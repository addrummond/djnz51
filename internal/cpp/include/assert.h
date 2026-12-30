#undef assert
#ifdef NDEBUG
#define assert(expr) ((void)0)
#elif defined(DJNZ51_ASSERT_HANDLER)
#define assert(expr) __djnz51_assert(#expr, (expr), DJNZ51_ASSERT_HANDLER())
#else
#define assert(expr) __djnz51_assert(#expr, (expr))
#endif

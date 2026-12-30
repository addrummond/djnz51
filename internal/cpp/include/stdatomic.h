#ifndef __DJNZ51_STDATOMIC_H
#define __DJNZ51_STDATOMIC_H

#include <stdint.h>

typedef enum {
    memory_order_relaxed, memory_order_consume, memory_order_acquire,
    memory_order_release, memory_order_acq_rel, memory_order_seq_cst
} memory_order;

#define ATOMIC_VAR_INIT(value) value
#define ATOMIC_FLAG_INIT 0
typedef _Atomic unsigned char atomic_flag;

typedef _Atomic _Bool atomic_bool;
typedef _Atomic char atomic_char;
typedef _Atomic signed char atomic_schar;
typedef _Atomic unsigned char atomic_uchar;
typedef _Atomic short atomic_short;
typedef _Atomic unsigned short atomic_ushort;
typedef _Atomic int atomic_int;
typedef _Atomic unsigned int atomic_uint;
typedef _Atomic long atomic_long;
typedef _Atomic unsigned long atomic_ulong;
typedef _Atomic long long atomic_llong;
typedef _Atomic unsigned long long atomic_ullong;
typedef _Atomic unsigned int atomic_char16_t;
typedef _Atomic unsigned long atomic_char32_t;
typedef _Atomic unsigned int atomic_wchar_t;
typedef _Atomic intptr_t atomic_intptr_t;
typedef _Atomic uintptr_t atomic_uintptr_t;
typedef _Atomic unsigned int atomic_size_t;
typedef _Atomic __int24 atomic_ptrdiff_t;
typedef _Atomic long long atomic_intmax_t;
typedef _Atomic unsigned long long atomic_uintmax_t;
typedef _Atomic int_least8_t atomic_int_least8_t;
typedef _Atomic uint_least8_t atomic_uint_least8_t;
typedef _Atomic int_fast8_t atomic_int_fast8_t;
typedef _Atomic uint_fast8_t atomic_uint_fast8_t;
typedef _Atomic int_least16_t atomic_int_least16_t;
typedef _Atomic uint_least16_t atomic_uint_least16_t;
typedef _Atomic int_fast16_t atomic_int_fast16_t;
typedef _Atomic uint_fast16_t atomic_uint_fast16_t;
typedef _Atomic int_least32_t atomic_int_least32_t;
typedef _Atomic uint_least32_t atomic_uint_least32_t;
typedef _Atomic int_fast32_t atomic_int_fast32_t;
typedef _Atomic uint_fast32_t atomic_uint_fast32_t;
typedef _Atomic int_least64_t atomic_int_least64_t;
typedef _Atomic uint_least64_t atomic_uint_least64_t;
typedef _Atomic int_fast64_t atomic_int_fast64_t;
typedef _Atomic uint_fast64_t atomic_uint_fast64_t;

/* Exchange and compare-exchange can require interrupt masking. */
#define ATOMIC_BOOL_LOCK_FREE 0
#define ATOMIC_CHAR_LOCK_FREE 0
#define ATOMIC_CHAR16_T_LOCK_FREE 0
#define ATOMIC_CHAR32_T_LOCK_FREE 0
#define ATOMIC_WCHAR_T_LOCK_FREE 0
#define ATOMIC_SHORT_LOCK_FREE 0
#define ATOMIC_INT_LOCK_FREE 0
#define ATOMIC_LONG_LOCK_FREE 0
#define ATOMIC_LLONG_LOCK_FREE 0
#define ATOMIC_POINTER_LOCK_FREE 0

#define atomic_init __djnz51_atomic_init
#define atomic_is_lock_free __djnz51_atomic_is_lock_free
#define atomic_thread_fence __djnz51_atomic_thread_fence
#define atomic_signal_fence __djnz51_atomic_signal_fence
#define atomic_load __djnz51_atomic_load
#define atomic_load_explicit __djnz51_atomic_load_explicit
#define atomic_store __djnz51_atomic_store
#define atomic_store_explicit __djnz51_atomic_store_explicit
#define atomic_exchange __djnz51_atomic_exchange
#define atomic_exchange_explicit __djnz51_atomic_exchange_explicit
#define atomic_compare_exchange_strong __djnz51_atomic_compare_exchange_strong
#define atomic_compare_exchange_strong_explicit __djnz51_atomic_compare_exchange_strong_explicit
#define atomic_compare_exchange_weak __djnz51_atomic_compare_exchange_weak
#define atomic_compare_exchange_weak_explicit __djnz51_atomic_compare_exchange_weak_explicit
#define atomic_fetch_add __djnz51_atomic_fetch_add
#define atomic_fetch_add_explicit __djnz51_atomic_fetch_add_explicit
#define atomic_fetch_sub __djnz51_atomic_fetch_sub
#define atomic_fetch_sub_explicit __djnz51_atomic_fetch_sub_explicit
#define atomic_fetch_and __djnz51_atomic_fetch_and
#define atomic_fetch_and_explicit __djnz51_atomic_fetch_and_explicit
#define atomic_fetch_or __djnz51_atomic_fetch_or
#define atomic_fetch_or_explicit __djnz51_atomic_fetch_or_explicit
#define atomic_fetch_xor __djnz51_atomic_fetch_xor
#define atomic_fetch_xor_explicit __djnz51_atomic_fetch_xor_explicit
#define atomic_flag_test_and_set __djnz51_atomic_flag_test_and_set
#define atomic_flag_test_and_set_explicit __djnz51_atomic_flag_test_and_set_explicit
#define atomic_flag_clear __djnz51_atomic_flag_clear
#define atomic_flag_clear_explicit __djnz51_atomic_flag_clear_explicit
#define kill_dependency(value) (value)

#endif

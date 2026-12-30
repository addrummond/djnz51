#ifndef __DJNZ51_CLANG_H
#define __DJNZ51_CLANG_H

/* Clang's MSP430 target has no 24-bit integer type. */
#define __int24 long
#define __float24 float
#define __djnz51_offsetof __builtin_offsetof
#define __djnz51_consteval_assert(condition, ...) ((void)sizeof(!!(condition)))
#define __djnz51_metadata(schema, group, item, field, value) ((void)sizeof((group) + (item) + (value)))
#define __djnz51_nop() ((void)0)
#define __djnz51_assert(text, condition, ...) \
    ((condition) ? (void)0 : (__VA_ARGS__ __VA_OPT__(,) __builtin_trap()))

/* Clang checks each file separately. Leave inline linkage to djnz51
   and allow unused helpers and variables from headers. */
#define inline __attribute__((unused))

/* MSP430 register constraints cannot describe 8051 operands. */
#define __asm__(...) ((void)0)

/* The language parser needs C23 attributes and bool, but firmware tests
   the C11 baseline in preprocessor conditionals. */
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wbuiltin-macro-redefined"
#undef __STDC_VERSION__
#define __STDC_VERSION__ 201112L
#pragma clang diagnostic pop

/* Use the target's stdatomic.h types, constants and public macros. */
#define __djnz51_atomic_init __c11_atomic_init
#define __djnz51_atomic_is_lock_free(p) ((void)sizeof(*(p)), false)
#define __djnz51_atomic_thread_fence __c11_atomic_thread_fence
#define __djnz51_atomic_signal_fence __c11_atomic_signal_fence
#define __djnz51_atomic_flag_clear_explicit(p, order) __c11_atomic_store(p, 0, order)
#define __djnz51_atomic_flag_clear(p) __djnz51_atomic_flag_clear_explicit(p, memory_order_seq_cst)
#define __djnz51_atomic_flag_test_and_set_explicit(p, order) ((_Bool)__c11_atomic_exchange(p, 1, order))
#define __djnz51_atomic_flag_test_and_set(p) __djnz51_atomic_flag_test_and_set_explicit(p, memory_order_seq_cst)
#define __djnz51_atomic_load_explicit __c11_atomic_load
#define __djnz51_atomic_load(p) \
    __c11_atomic_load(p, memory_order_seq_cst)
#define __djnz51_atomic_store_explicit __c11_atomic_store
#define __djnz51_atomic_store(p, value) \
    __c11_atomic_store(p, value, memory_order_seq_cst)
#define __djnz51_atomic_exchange_explicit __c11_atomic_exchange
#define __djnz51_atomic_exchange(p, value) \
    __c11_atomic_exchange(p, value, memory_order_seq_cst)
#define __djnz51_atomic_fetch_add_explicit __c11_atomic_fetch_add
#define __djnz51_atomic_fetch_add(p, value) \
    __c11_atomic_fetch_add(p, value, memory_order_seq_cst)
#define __djnz51_atomic_fetch_sub_explicit __c11_atomic_fetch_sub
#define __djnz51_atomic_fetch_sub(p, value) \
    __c11_atomic_fetch_sub(p, value, memory_order_seq_cst)
#define __djnz51_atomic_fetch_and_explicit __c11_atomic_fetch_and
#define __djnz51_atomic_fetch_and(p, value) \
    __c11_atomic_fetch_and(p, value, memory_order_seq_cst)
#define __djnz51_atomic_fetch_or_explicit __c11_atomic_fetch_or
#define __djnz51_atomic_fetch_or(p, value) \
    __c11_atomic_fetch_or(p, value, memory_order_seq_cst)
#define __djnz51_atomic_fetch_xor_explicit __c11_atomic_fetch_xor
#define __djnz51_atomic_fetch_xor(p, value) \
    __c11_atomic_fetch_xor(p, value, memory_order_seq_cst)
#define __djnz51_atomic_compare_exchange_strong_explicit __c11_atomic_compare_exchange_strong
#define __djnz51_atomic_compare_exchange_strong(p, expected, desired) \
    __c11_atomic_compare_exchange_strong(p, expected, desired, memory_order_seq_cst, memory_order_seq_cst)
#define __djnz51_atomic_compare_exchange_weak_explicit __c11_atomic_compare_exchange_weak
#define __djnz51_atomic_compare_exchange_weak(p, expected, desired) \
    __c11_atomic_compare_exchange_weak(p, expected, desired, memory_order_seq_cst, memory_order_seq_cst)

#endif

export const TICKET = 1000; // cents

// Buy 3, get 1 free.
export function total(qty) {
  return (qty >= 4 ? qty - 1 : qty) * TICKET;
}

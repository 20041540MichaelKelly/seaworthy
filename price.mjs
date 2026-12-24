export const TICKET = 1000; // cents

// Buy 3, get 1 free: every fourth ticket costs nothing.
export function total(qty) {
  return (qty - Math.floor(qty / 4)) * TICKET;
}

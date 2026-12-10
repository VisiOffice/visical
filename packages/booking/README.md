# @visioffice/booking

Embeddable React booking component for [VisiCal](https://visical.app), licensed under **Apache-2.0**.

```tsx
import { Booking } from "@visioffice/booking";
import "@visioffice/booking/styles.css";

<Booking
  apiBaseUrl="https://visical.app"
  ownerSlug="robert"
  eventSlug="30min"
  onBooked={(booking) => console.log(booking)}
/>;
```

## License

Apache-2.0. See [LICENSE](./LICENSE).
